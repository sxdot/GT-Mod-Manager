package analytics

import (
	"context"
	"database/sql"
	"sort"
	"strings"
	"time"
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

// DownloadCount is the clicks on one download button.
type DownloadCount struct {
	Download
	Clicks int64 `json:"clicks"`
}

type Summary struct {
	Downloads     []DownloadCount `json:"downloads"`
	Days          int             `json:"days"`
	Views         int64           `json:"views"`
	Visitors      int64           `json:"visitors"`
	ViewsToday    int64           `json:"viewsToday"`
	VisitorsToday int64           `json:"visitorsToday"`
	BotViews      int64           `json:"botViews"`
	AllTimeViews  int64           `json:"allTimeViews"`
	Daily         []Day           `json:"daily"`
	Pages         []Count         `json:"pages"`
	Browsers      []Count         `json:"browsers"`
	OS            []Count         `json:"os"`
	Devices       []Count         `json:"devices"`
	Countries     []Count         `json:"countries"`
	Cities        []Count         `json:"cities"`
	Referrers     []Count         `json:"referrers"`
	TopVisitors   []Visitor       `json:"topVisitors"`
	Recent        []RecentView    `json:"recent"`
}

// location is where an IP address was looked up to be, as the page shows it.
func location(city, region, country string) string {
	text := city
	if city != "" && region != "" && region != city {
		text += ", " + region
	}
	if country != "" && (city != "" || region != "") {
		text += ", "
	}
	text = strings.TrimSpace(text + country)
	if text == "" {
		return "Pending lookup"
	}
	return text
}

// top is a tally's most counted labels, at most limit of them (ties in label order).
func top(tally map[string]int64, limit int) []Count {
	out := make([]Count, 0, len(tally))
	for label, n := range tally {
		out = append(out, Count{Label: label, Views: n})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Views != out[j].Views {
			return out[i].Views > out[j].Views
		}
		return out[i].Label < out[j].Label
	})
	if len(out) > limit {
		out = out[:limit]
	}
	return out
}

// BuildSummary reports human (non-bot) traffic over the last days days. Dates are UTC.
//
// It reads the range's views once and counts them here: a query per figure took the small VPS 20 s and more, held the
// site's one database connection all that time, and was cancelled by the page's next refresh before it finished.
func BuildSummary(ctx context.Context, db *sql.DB, days int) (*Summary, error) {
	since := "-" + itoa(days) + " days"
	s := &Summary{Days: days}
	now := time.Now().UTC()
	today := now.Format("2006-01-02")
	firstDay := now.AddDate(0, 0, -(days - 1)).Format("2006-01-02")

	rows, err := db.QueryContext(ctx, `SELECT p.viewed_at, p.path, p.ip, p.browser, p.os, p.device, p.referrer, p.is_bot,
			COALESCE(g.city, ''), COALESCE(g.region, ''), COALESCE(g.country, '')
		FROM page_views p LEFT JOIN ip_geo g ON g.ip = p.ip
		WHERE p.viewed_at >= datetime('now', ?) ORDER BY p.id`, since)
	if err != nil {
		return nil, err
	}
	visitors := map[string]*Visitor{}
	visitorsToday := map[string]bool{}
	dayViews := map[string]int64{}
	dayVisitors := map[string]map[string]bool{}
	pages, browsers, systems, devices := map[string]int64{}, map[string]int64{}, map[string]int64{}, map[string]int64{}
	countries, cities, referrers := map[string]int64{}, map[string]int64{}, map[string]int64{}
	for rows.Next() {
		var at, path, ip, browser, system, device, referrer, city, region, country string
		var bot bool
		if err := rows.Scan(&at, &path, &ip, &browser, &system, &device, &referrer, &bot, &city, &region, &country); err != nil {
			rows.Close()
			return nil, err
		}
		if bot {
			s.BotViews++
			continue
		}
		s.Views++
		day := at
		if len(day) > 10 {
			day = day[:10]
		}
		if day >= today {
			s.ViewsToday++
			visitorsToday[ip] = true
		}
		if day >= firstDay {
			dayViews[day]++
			if dayVisitors[day] == nil {
				dayVisitors[day] = map[string]bool{}
			}
			dayVisitors[day][ip] = true
		}
		place := location(city, region, country)
		pages[path]++
		browsers[browser]++
		systems[system]++
		devices[device]++
		if country == "" {
			country = "Pending lookup"
		}
		countries[country]++
		cities[place]++
		if referrer == "" {
			referrer = "Direct / none"
		}
		referrers[referrer]++
		v := visitors[ip]
		if v == nil {
			v = &Visitor{IP: ip}
			visitors[ip] = v
		}
		// rows come oldest first, so the last seen browser and OS are the visitor's latest
		v.Views++
		v.LastSeen, v.Browser, v.OS, v.Location = at, browser, system, place
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	rows.Close()

	s.Visitors, s.VisitorsToday = int64(len(visitors)), int64(len(visitorsToday))
	s.Daily = []Day{}
	for day, n := range dayViews {
		s.Daily = append(s.Daily, Day{Date: day, Views: n, Visitors: int64(len(dayVisitors[day]))})
	}
	sort.Slice(s.Daily, func(i, j int) bool { return s.Daily[i].Date < s.Daily[j].Date })
	s.Pages, s.Browsers, s.OS, s.Devices = top(pages, 20), top(browsers, 12), top(systems, 12), top(devices, 6)
	s.Countries, s.Cities, s.Referrers = top(countries, 20), top(cities, 20), top(referrers, 15)
	s.TopVisitors = make([]Visitor, 0, len(visitors))
	for _, v := range visitors {
		s.TopVisitors = append(s.TopVisitors, *v)
	}
	sort.Slice(s.TopVisitors, func(i, j int) bool {
		a, b := s.TopVisitors[i], s.TopVisitors[j]
		if a.Views != b.Views {
			return a.Views > b.Views
		}
		return a.IP < b.IP
	})
	if len(s.TopVisitors) > 25 {
		s.TopVisitors = s.TopVisitors[:25]
	}

	if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM page_views WHERE is_bot = 0`).Scan(&s.AllTimeViews); err != nil {
		return nil, err
	}

	clicks := map[[2]string]int64{}
	rows, err = db.QueryContext(ctx, `SELECT product, platform, COUNT(*) FROM download_clicks
		WHERE clicked_at >= datetime('now', ?) GROUP BY product, platform`, since)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var product, platform string
		var n int64
		if err := rows.Scan(&product, &platform, &n); err != nil {
			rows.Close()
			return nil, err
		}
		clicks[[2]string{product, platform}] = n
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	rows.Close()
	for _, d := range Downloads {
		s.Downloads = append(s.Downloads, DownloadCount{Download: d, Clicks: clicks[[2]string{d.Product, d.Platform}]})
	}

	rows, err = db.QueryContext(ctx, `SELECT p.viewed_at, p.path, p.ip,
			COALESCE(g.city, ''), COALESCE(g.region, ''), COALESCE(g.country, ''),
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
		var city, region, country string
		if err := rows.Scan(&v.Time, &v.Path, &v.IP, &city, &region, &country, &v.Browser, &v.OS, &v.Device); err != nil {
			return nil, err
		}
		v.Location = location(city, region, country)
		s.Recent = append(s.Recent, v)
	}
	return s, rows.Err()
}
