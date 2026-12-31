package analytics

import (
	"context"
	"database/sql"
	"log"
	"net/http"
	"strings"
	"time"
)

// DownloadLogDays is how long the log of mod downloads is kept: it holds visitors' addresses.
const DownloadLogDays = 14

const downloadLogSchema = `
	CREATE TABLE IF NOT EXISTS download_log (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		started_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
		ip TEXT NOT NULL,
		kind TEXT NOT NULL,
		version_id INTEGER NOT NULL,
		label TEXT NOT NULL DEFAULT '',
		bytes INTEGER NOT NULL DEFAULT 0,
		seconds REAL NOT NULL DEFAULT 0,
		result TEXT NOT NULL,
		ranged INTEGER NOT NULL DEFAULT 0,
		user_agent TEXT NOT NULL DEFAULT ''
	);

	CREATE INDEX IF NOT EXISTS idx_download_log_time ON download_log(started_at);
`

// What became of a logged download.
const (
	DownloadComplete = "complete" // everything asked for was sent
	DownloadPartial  = "partial"  // it stopped before that
	DownloadRefused  = "refused"  // the address already had one running
	// The browser was sent to R2, which has the archive: how it went on is not known here.
	DownloadRedirected = "redirected"
)

// ModDownload is one download of a mod's archive, or of one car out of it for an online race.
type ModDownload struct {
	Kind      string // "mod" or "car"
	VersionID int64
	Label     string // the car
	Started   time.Time
	Bytes     int64
	Result    string
}

// LogModDownload keeps a download once it is over. A log that fails never fails the download.
func LogModDownload(db *sql.DB, r *http.Request, d ModDownload) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	agent := r.UserAgent()
	if len(agent) > 200 {
		agent = agent[:200]
	}
	if _, err := db.ExecContext(ctx, `INSERT INTO download_log
		(started_at, ip, kind, version_id, label, bytes, seconds, result, ranged, user_agent)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		d.Started.UTC().Format(time.DateTime), ClientIP(r), d.Kind, d.VersionID, d.Label, d.Bytes,
		time.Since(d.Started).Seconds(), d.Result, r.Header.Get("Range") != "", strings.ToValidUTF8(agent, "")); err != nil {
		log.Printf("Log download of version %d: %v", d.VersionID, err)
	}
}

type DownloadAddress struct {
	IP        string `json:"ip"`
	Location  string `json:"location"`
	Downloads int64  `json:"downloads"`
	Files     int64  `json:"files"`
	Refused   int64  `json:"refused"`
	Bytes     int64  `json:"bytes"`
	Client    string `json:"client"`
	LastSeen  string `json:"lastSeen"`
}

type DownloadFile struct {
	Label     string `json:"label"`
	Downloads int64  `json:"downloads"`
	Addresses int64  `json:"addresses"`
	Bytes     int64  `json:"bytes"`
}

type DownloadEntry struct {
	Time     string  `json:"time"`
	Label    string  `json:"label"`
	IP       string  `json:"ip"`
	Location string  `json:"location"`
	Bytes    int64   `json:"bytes"`
	Seconds  float64 `json:"seconds"`
	Result   string  `json:"result"`
	Client   string  `json:"client"`
}

// DownloadSummary is the administrators' view of the download log.
type DownloadSummary struct {
	Days         int               `json:"days"`
	Downloads    int64             `json:"downloads"`
	Complete     int64             `json:"complete"`
	Refused      int64             `json:"refused"`
	Bytes        int64             `json:"bytes"`
	Addresses    int64             `json:"addresses"`
	TopAddresses []DownloadAddress `json:"topAddresses"`
	TopFiles     []DownloadFile    `json:"topFiles"`
	Recent       []DownloadEntry   `json:"recent"`
}

// clientName is a short name for what downloaded: the browser and system, or how an app or script names itself.
func clientName(agent string) string {
	a := ParseUserAgent(agent)
	switch {
	case agent == "":
		return "No name given"
	case a.Bot || a.Browser == "Other":
		return agent
	}
	return a.Browser + ", " + a.OS
}

const downloadLabel = `CASE WHEN d.kind = 'car' THEN 'Race car: ' || d.label
	ELSE COALESCE(m.name || ' ' || v.version, 'Deleted mod') END`

const downloadPlace = `COALESCE((SELECT TRIM(g.city || ', ' || g.country, ', ') FROM ip_geo g WHERE g.ip = d.ip), '')`

// BuildDownloadSummary sums up the last days of the download log.
func BuildDownloadSummary(ctx context.Context, db *sql.DB, days int) (*DownloadSummary, error) {
	days = min(max(days, 1), DownloadLogDays)
	since := time.Now().UTC().AddDate(0, 0, -days).Format(time.DateTime)
	s := &DownloadSummary{Days: days, TopAddresses: []DownloadAddress{}, TopFiles: []DownloadFile{}, Recent: []DownloadEntry{}}
	if err := db.QueryRowContext(ctx, `SELECT COALESCE(SUM(result <> 'refused'), 0), COALESCE(SUM(result = 'complete'), 0),
		COALESCE(SUM(result = 'refused'), 0), COALESCE(SUM(bytes), 0), COUNT(DISTINCT ip)
		FROM download_log WHERE started_at >= ?`, since).
		Scan(&s.Downloads, &s.Complete, &s.Refused, &s.Bytes, &s.Addresses); err != nil {
		return nil, err
	}
	each := func(query string, scan func(*sql.Rows) error) error {
		rows, err := db.QueryContext(ctx, query, since)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			if err := scan(rows); err != nil {
				return err
			}
		}
		return rows.Err()
	}
	// (SQLite takes the bare user_agent from the row with the highest started_at)
	if err := each(`SELECT d.ip, `+downloadPlace+`, SUM(d.result <> 'refused'), COUNT(DISTINCT d.version_id),
		SUM(d.result = 'refused'), SUM(d.bytes), d.user_agent, CAST(MAX(d.started_at) AS TEXT)
		FROM download_log d WHERE d.started_at >= ? GROUP BY d.ip ORDER BY SUM(d.bytes) DESC, d.ip LIMIT 25`,
		func(rows *sql.Rows) error {
			var a DownloadAddress
			err := rows.Scan(&a.IP, &a.Location, &a.Downloads, &a.Files, &a.Refused, &a.Bytes, &a.Client, &a.LastSeen)
			a.Client = clientName(a.Client)
			s.TopAddresses = append(s.TopAddresses, a)
			return err
		}); err != nil {
		return nil, err
	}
	const from = ` FROM download_log d LEFT JOIN mod_versions v ON v.id = d.version_id LEFT JOIN mods m ON m.id = v.mod_id
		WHERE d.started_at >= ? `
	if err := each(`SELECT `+downloadLabel+`, COUNT(*), COUNT(DISTINCT d.ip), SUM(d.bytes)`+from+`
		AND d.result <> 'refused' GROUP BY 1 ORDER BY SUM(d.bytes) DESC, 1 LIMIT 25`,
		func(rows *sql.Rows) error {
			var f DownloadFile
			err := rows.Scan(&f.Label, &f.Downloads, &f.Addresses, &f.Bytes)
			s.TopFiles = append(s.TopFiles, f)
			return err
		}); err != nil {
		return nil, err
	}
	err := each(`SELECT CAST(d.started_at AS TEXT), `+downloadLabel+`, d.ip, `+downloadPlace+`, d.bytes, d.seconds, d.result, d.user_agent`+
		from+`ORDER BY d.id DESC LIMIT 100`,
		func(rows *sql.Rows) error {
			var e DownloadEntry
			err := rows.Scan(&e.Time, &e.Label, &e.IP, &e.Location, &e.Bytes, &e.Seconds, &e.Result, &e.Client)
			e.Client = clientName(e.Client)
			s.Recent = append(s.Recent, e)
			return err
		})
	return s, err
}
