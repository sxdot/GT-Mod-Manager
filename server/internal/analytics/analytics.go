// Package analytics records page views for the website and summarises them
// for the administrator analytics page.
package analytics

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"
)

const Schema = downloadLogSchema + `
	CREATE TABLE IF NOT EXISTS page_views (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		viewed_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
		path TEXT NOT NULL,
		ip TEXT NOT NULL,
		browser TEXT NOT NULL,
		os TEXT NOT NULL,
		device TEXT NOT NULL,
		referrer TEXT NOT NULL DEFAULT '',
		is_bot INTEGER NOT NULL DEFAULT 0
	);

	CREATE INDEX IF NOT EXISTS idx_page_views_time ON page_views(viewed_at);
	CREATE INDEX IF NOT EXISTS idx_page_views_ip ON page_views(ip);

	CREATE TABLE IF NOT EXISTS download_clicks (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		clicked_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
		product TEXT NOT NULL,
		platform TEXT NOT NULL
	);

	CREATE INDEX IF NOT EXISTS idx_download_clicks_time ON download_clicks(clicked_at);

	CREATE TABLE IF NOT EXISTS ip_geo (
		ip TEXT PRIMARY KEY,
		country TEXT NOT NULL DEFAULT '',
		country_code TEXT NOT NULL DEFAULT '',
		region TEXT NOT NULL DEFAULT '',
		city TEXT NOT NULL DEFAULT '',
		looked_up_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
	);
`

type view struct {
	path, ip, browser, os, device, referrer string
	bot                                     bool
}

// Recorder collects page views without blocking requests.
type Recorder struct {
	DB            *sql.DB
	GeoLookup     bool // resolve IP locations with ip-api.com
	RetentionDays int
	queue         chan view
}

func NewRecorder(db *sql.DB, geoLookup bool, retentionDays int) *Recorder {
	if retentionDays < 1 {
		retentionDays = 365
	}
	return &Recorder{DB: db, GeoLookup: geoLookup, RetentionDays: retentionDays,
		queue: make(chan view, 1024)}
}

// Run writes queued views, prunes old rows and resolves locations.
func (rec *Recorder) Run(ctx context.Context) {
	flush := time.NewTicker(2 * time.Second)
	prune := time.NewTicker(24 * time.Hour)
	geo := time.NewTicker(30 * time.Second)
	defer flush.Stop()
	defer prune.Stop()
	defer geo.Stop()
	rec.prune(ctx)
	var pending []view
	for {
		select {
		case <-ctx.Done():
			rec.write(context.Background(), pending)
			return
		case v := <-rec.queue:
			pending = append(pending, v)
			if len(pending) >= 100 {
				rec.write(ctx, pending)
				pending = pending[:0]
			}
		case <-flush.C:
			rec.write(ctx, pending)
			pending = pending[:0]
		case <-prune.C:
			rec.prune(ctx)
		case <-geo.C:
			if rec.GeoLookup {
				rec.resolveLocations(ctx)
			}
		}
	}
}

func (rec *Recorder) write(ctx context.Context, views []view) {
	if len(views) == 0 {
		return
	}
	tx, err := rec.DB.BeginTx(ctx, nil)
	if err != nil {
		log.Printf("Analytics: begin: %v", err)
		return
	}
	defer tx.Rollback()
	for _, v := range views {
		if _, err := tx.ExecContext(ctx, `INSERT INTO page_views
			(path, ip, browser, os, device, referrer, is_bot) VALUES (?, ?, ?, ?, ?, ?, ?)`,
			v.path, v.ip, v.browser, v.os, v.device, v.referrer, v.bot); err != nil {
			log.Printf("Analytics: insert: %v", err)
			return
		}
	}
	if err := tx.Commit(); err != nil {
		log.Printf("Analytics: commit: %v", err)
	}
}

func (rec *Recorder) prune(ctx context.Context) {
	if _, err := rec.DB.ExecContext(ctx,
		`DELETE FROM page_views WHERE viewed_at < datetime('now', ?)`,
		"-"+itoa(rec.RetentionDays)+" days"); err != nil {
		log.Printf("Analytics: prune: %v", err)
	}
	if _, err := rec.DB.ExecContext(ctx,
		`DELETE FROM download_clicks WHERE clicked_at < datetime('now', ?)`,
		"-"+itoa(rec.RetentionDays)+" days"); err != nil {
		log.Printf("Analytics: prune download clicks: %v", err)
	}
	if _, err := rec.DB.ExecContext(ctx,
		`DELETE FROM download_log WHERE started_at < datetime('now', ?)`,
		"-"+itoa(DownloadLogDays)+" days"); err != nil {
		log.Printf("Analytics: prune download log: %v", err)
	}
}

// Middleware records successful GET requests for website pages.
func (rec *Recorder) Middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || !trackedPath(r.URL.Path) {
			next.ServeHTTP(w, r)
			return
		}
		sw := &statusWriter{ResponseWriter: w, status: http.StatusOK}
		next.ServeHTTP(sw, r)
		if sw.status != http.StatusOK {
			return
		}
		ua := r.UserAgent()
		agent := ParseUserAgent(ua)
		v := view{path: r.URL.Path, ip: ClientIP(r), browser: agent.Browser,
			os: agent.OS, device: agent.Device, bot: agent.Bot,
			referrer: referrerHost(r.Referer(), r.Host)}
		select {
		case rec.queue <- v:
		default: // drop rather than slow the site down
		}
	})
}

func trackedPath(path string) bool {
	// Only the game document is a page view, never its WASM, JS or worker assets.
	if path == "/gt3" || strings.HasPrefix(path, "/gt3/") {
		return path == "/gt3/"
	}
	for _, prefix := range []string{"/static/", "/api/", "/admin"} {
		if strings.HasPrefix(path, prefix) {
			return false
		}
	}
	// The Discover page's own script asks for new results while the visitor types; that is one view, not many.
	return path != "/favicon.ico" && path != "/robots.txt" && path != "/mod-manager/results"
}

type statusWriter struct {
	http.ResponseWriter
	status int
}

func (w *statusWriter) WriteHeader(status int) {
	w.status = status
	w.ResponseWriter.WriteHeader(status)
}

func (w *statusWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

// ClientIP trusts X-Forwarded-For only from the local Caddy proxy.
func ClientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	if ip := net.ParseIP(host); ip != nil && ip.IsLoopback() {
		parts := strings.Split(r.Header.Get("X-Forwarded-For"), ",")
		if parsed := net.ParseIP(strings.TrimSpace(parts[len(parts)-1])); parsed != nil {
			return parsed.String()
		}
	}
	return host
}

func referrerHost(ref, ownHost string) string {
	if ref == "" {
		return ""
	}
	u, err := url.Parse(ref)
	if err != nil || u.Hostname() == "" || strings.EqualFold(u.Host, ownHost) {
		return ""
	}
	return strings.TrimPrefix(strings.ToLower(u.Hostname()), "www.")
}

// resolveLocations looks up up to 100 unresolved public IPs per call.
// ip-api.com's free batch endpoint allows 15 requests a minute; this makes 2.
func (rec *Recorder) resolveLocations(ctx context.Context) {
	rows, err := rec.DB.QueryContext(ctx, `SELECT DISTINCT p.ip FROM page_views p
		LEFT JOIN ip_geo g ON g.ip = p.ip WHERE g.ip IS NULL LIMIT 300`)
	if err != nil {
		log.Printf("Analytics: geo query: %v", err)
		return
	}
	var public []string
	var private []string
	for rows.Next() {
		var ip string
		if rows.Scan(&ip) == nil {
			if isPublic(ip) {
				if len(public) < 100 {
					public = append(public, ip)
				}
			} else {
				private = append(private, ip)
			}
		}
	}
	rows.Close()
	for _, ip := range private {
		rec.saveGeo(ctx, ip, "Private network", "", "", "")
	}
	if len(public) == 0 {
		return
	}
	body, _ := json.Marshal(public)
	reqCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodPost,
		"http://ip-api.com/batch?fields=status,country,countryCode,regionName,city,query",
		bytes.NewReader(body))
	if err != nil {
		return
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		log.Printf("Analytics: geo lookup: %v", err)
		return
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		log.Printf("Analytics: geo lookup status %d", resp.StatusCode)
		return
	}
	var results []struct {
		Status, Country, CountryCode, RegionName, City, Query string
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&results); err != nil {
		log.Printf("Analytics: geo decode: %v", err)
		return
	}
	for _, g := range results {
		if g.Status != "success" {
			g.Country = "Unknown"
		}
		rec.saveGeo(ctx, g.Query, g.Country, g.CountryCode, g.RegionName, g.City)
	}
}

func (rec *Recorder) saveGeo(ctx context.Context, ip, country, code, region, city string) {
	if _, err := rec.DB.ExecContext(ctx, `INSERT OR REPLACE INTO ip_geo
		(ip, country, country_code, region, city) VALUES (?, ?, ?, ?, ?)`,
		ip, country, code, region, city); err != nil {
		log.Printf("Analytics: save geo: %v", err)
	}
}

var cgnat = &net.IPNet{IP: net.IPv4(100, 64, 0, 0), Mask: net.CIDRMask(10, 32)}

func isPublic(raw string) bool {
	ip := net.ParseIP(raw)
	return ip != nil && !ip.IsLoopback() && !ip.IsPrivate() && !ip.IsLinkLocalUnicast() &&
		!ip.IsUnspecified() && !cgnat.Contains(ip)
}

func itoa(n int) string {
	b, _ := json.Marshal(n)
	return string(b)
}
