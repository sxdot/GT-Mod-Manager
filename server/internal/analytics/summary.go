package analytics

import (
	"context"
	"database/sql"
)

type Count struct {
	Label string `json:"label"`
	Views int64  `json:"views"`
}

type Day struct {
	Date     string `json:"date"`
	Views    int64  `json:"views"`
	Visitors int64  `json:"visitors"`
}

type Visitor struct {
	IP       string `json:"ip"`
	Location string `json:"location"`
	Views    int64  `json:"views"`
	LastSeen string `json:"lastSeen"`
	Browser  string `json:"browser"`
	OS       string `json:"os"`
}

type RecentView struct {
	Time     string `json:"time"`
	Path     string `json:"path"`
	IP       string `json:"ip"`
	Location string `json:"location"`
	Browser  string `json:"browser"`
	OS       string `json:"os"`
	Device   string `json:"device"`
}

type Summary struct {
	Sites                []Count      `json:"sites"`
	SpecIIDownloadClicks []Count      `json:"speciiDownloadClicks"`
	Days                 int          `json:"days"`
	Views                int64        `json:"views"`
	Visitors             int64        `json:"visitors"`
	ViewsToday           int64        `json:"viewsToday"`
	VisitorsToday        int64        `json:"visitorsToday"`
	BotViews             int64        `json:"botViews"`
	AllTimeViews         int64        `json:"allTimeViews"`
	Daily                []Day        `json:"daily"`
	Pages                []Count      `json:"pages"`
	Browsers             []Count      `json:"browsers"`
	OS                   []Count      `json:"os"`
	Devices              []Count      `json:"devices"`
	Countries            []Count      `json:"countries"`
	Cities               []Count      `json:"cities"`
	Referrers            []Count      `json:"referrers"`
	TopVisitors          []Visitor    `json:"topVisitors"`
	Recent               []RecentView `json:"recent"`
}

const locationExpr = `COALESCE(NULLIF(TRIM(
	COALESCE(g.city, '') ||
	CASE WHEN g.city <> '' AND g.region <> '' AND g.region <> g.city THEN ', ' || g.region ELSE '' END ||
	CASE WHEN g.country <> '' AND (g.city <> '' OR g.region <> '') THEN ', ' ELSE '' END ||
	COALESCE(g.country, '')), ''), 'Pending lookup')`

// BuildSummary reports human (non-bot) traffic over the last days days.
// Dates are UTC.
func BuildSummary(ctx context.Context, db *sql.DB, days int) (*Summary, error) {
	since := "-" + itoa(days) + " days"
	s := &Summary{Days: days}
	scalar := func(query string, dest *int64, args ...any) error {
		return db.QueryRowContext(ctx, query, args...).Scan(dest)
	}
	for _, q := range []struct {
		sql  string
		dest *int64
		args []any
	}{
		{`SELECT COUNT(*) FROM page_views WHERE is_bot = 0 AND viewed_at >= datetime('now', ?)`, &s.Views, []any{since}},
		{`SELECT COUNT(DISTINCT ip) FROM page_views WHERE is_bot = 0 AND viewed_at >= datetime('now', ?)`, &s.Visitors, []any{since}},
		{`SELECT COUNT(*) FROM page_views WHERE is_bot = 0 AND viewed_at >= date('now')`, &s.ViewsToday, nil},
		{`SELECT COUNT(DISTINCT ip) FROM page_views WHERE is_bot = 0 AND viewed_at >= date('now')`, &s.VisitorsToday, nil},
		{`SELECT COUNT(*) FROM page_views WHERE is_bot = 1 AND viewed_at >= datetime('now', ?)`, &s.BotViews, []any{since}},
		{`SELECT COUNT(*) FROM page_views WHERE is_bot = 0`, &s.AllTimeViews, nil},
	} {
		if err := scalar(q.sql, q.dest, q.args...); err != nil {
			return nil, err
		}
	}

	rows, err := db.QueryContext(ctx, `SELECT date(viewed_at), COUNT(*), COUNT(DISTINCT ip)
		FROM page_views WHERE is_bot = 0 AND viewed_at >= date('now', ?)
		GROUP BY 1 ORDER BY 1`, "-"+itoa(days-1)+" days")
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var d Day
		if err := rows.Scan(&d.Date, &d.Views, &d.Visitors); err != nil {
			rows.Close()
			return nil, err
		}
		s.Daily = append(s.Daily, d)
	}
	rows.Close()

	counts := func(expr string, limit int, join bool) ([]Count, error) {
		from := "page_views p"
		if join {
			from += " LEFT JOIN ip_geo g ON g.ip = p.ip"
		}
		rows, err := db.QueryContext(ctx, `SELECT `+expr+` AS label, COUNT(*) AS n FROM `+from+`
			WHERE p.is_bot = 0 AND p.viewed_at >= datetime('now', ?)
			GROUP BY label ORDER BY n DESC LIMIT ?`, since, limit)
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		out := []Count{}
		for rows.Next() {
			var c Count
			if err := rows.Scan(&c.Label, &c.Views); err != nil {
				return nil, err
			}
			out = append(out, c)
		}
		return out, rows.Err()
	}
	for _, c := range []struct {
		dest  *[]Count
		expr  string
		limit int
		join  bool
	}{
		{&s.Sites, "CASE WHEN p.path = '/gt4-re-specii' THEN 'GT4 SpecII Revisited' WHEN p.path IN ('/gt3', '/gt3/', '/gt3/index.html') THEN 'GT3 Revisited Web' ELSE 'GT Mod Manager' END", 3, false},
		{&s.Pages, "p.path", 20, false},
		{&s.Browsers, "p.browser", 12, false},
		{&s.OS, "p.os", 12, false},
		{&s.Devices, "p.device", 6, false},
		{&s.Countries, "COALESCE(NULLIF(g.country, ''), 'Pending lookup')", 20, true},
		{&s.Cities, locationExpr, 20, true},
		{&s.Referrers, "COALESCE(NULLIF(p.referrer, ''), 'Direct / none')", 15, false},
	} {
		if *c.dest, err = counts(c.expr, c.limit, c.join); err != nil {
			return nil, err
		}
	}

	clickCounts := map[string]int64{"Windows": 0, "Linux": 0, "Android": 0}
	rows, err = db.QueryContext(ctx, `SELECT platform, COUNT(*) FROM specii_download_clicks
		WHERE clicked_at >= datetime('now', ?) GROUP BY platform`, since)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var platform string
		var count int64
		if err := rows.Scan(&platform, &count); err != nil {
			rows.Close()
			return nil, err
		}
		switch platform {
		case "windows":
			clickCounts["Windows"] = count
		case "linux":
			clickCounts["Linux"] = count
		case "android":
			clickCounts["Android"] = count
		}
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	rows.Close()
	s.SpecIIDownloadClicks = []Count{
		{Label: "Windows", Views: clickCounts["Windows"]},
		{Label: "Linux", Views: clickCounts["Linux"]},
		{Label: "Android", Views: clickCounts["Android"]},
	}

	rows, err = db.QueryContext(ctx, `SELECT p.ip, `+locationExpr+`, COUNT(*), MAX(p.viewed_at),
		(SELECT browser FROM page_views WHERE ip = p.ip ORDER BY id DESC LIMIT 1),
		(SELECT os FROM page_views WHERE ip = p.ip ORDER BY id DESC LIMIT 1)
		FROM page_views p LEFT JOIN ip_geo g ON g.ip = p.ip
		WHERE p.is_bot = 0 AND p.viewed_at >= datetime('now', ?)
		GROUP BY p.ip ORDER BY COUNT(*) DESC LIMIT 25`, since)
	if err != nil {
		return nil, err
	}
	s.TopVisitors = []Visitor{}
	for rows.Next() {
		var v Visitor
		if err := rows.Scan(&v.IP, &v.Location, &v.Views, &v.LastSeen, &v.Browser, &v.OS); err != nil {
			rows.Close()
			return nil, err
		}
		s.TopVisitors = append(s.TopVisitors, v)
	}
	rows.Close()

	rows, err = db.QueryContext(ctx, `SELECT p.viewed_at, p.path, p.ip, `+locationExpr+`,
		p.browser, p.os, p.device
		FROM page_views p LEFT JOIN ip_geo g ON g.ip = p.ip
		WHERE p.is_bot = 0 ORDER BY p.id DESC LIMIT 50`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	s.Recent = []RecentView{}
	for rows.Next() {
		var v RecentView
		if err := rows.Scan(&v.Time, &v.Path, &v.IP, &v.Location, &v.Browser, &v.OS, &v.Device); err != nil {
			return nil, err
		}
		s.Recent = append(s.Recent, v)
	}
	return s, rows.Err()
}
