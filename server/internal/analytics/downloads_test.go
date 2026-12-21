package analytics

import (
	"context"
	"database/sql"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	_ "modernc.org/sqlite"
)

func TestDownloadClicksAndSummary(t *testing.T) {
	db, err := sql.Open("sqlite", filepath.Join(t.TempDir(), "analytics.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	ctx := context.Background()
	// a database from before: SpecII's clicks alone, in their own table
	if _, err := db.Exec(Schema + `CREATE TABLE specii_download_clicks (id INTEGER PRIMARY KEY AUTOINCREMENT,
			clicked_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP, platform TEXT NOT NULL);
		INSERT INTO specii_download_clicks (platform) VALUES ('windows'), ('windows'), ('android');
		INSERT INTO specii_download_clicks (platform, clicked_at) VALUES ('linux', datetime('now', '-40 days'));`); err != nil {
		t.Fatal(err)
	}
	for range 2 { // the second run finds nothing left to move
		if err := MigrateDownloadClicks(ctx, db); err != nil {
			t.Fatal(err)
		}
	}

	mux := http.NewServeMux()
	RegisterDownloadRoutes(mux, db)
	human := "Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 Chrome/131.0.0.0 Safari/537.36"
	click := func(path, ua string, want int) string {
		t.Helper()
		r := httptest.NewRequest("GET", path, nil)
		r.Header.Set("User-Agent", ua)
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("%s: %d, want %d", path, w.Code, want)
		}
		return w.Header().Get("Location")
	}
	if to := click("/gt4-re-specii/download/oculus-vr", human, 302); to != speciiReleases {
		t.Fatalf("Oculus VR went to %q", to)
	}
	click("/gt4-re-specii/download/macos", human, 302)
	click("/gt4-re-specii/download/windows-vr", human, 302)
	click("/gt4-re-specii/download/windows-vr", "Mozilla/5.0 (compatible; Discordbot/2.0; +https://discordapp.com)", 302)
	if to := click("/mod-manager/download", human, 302); to != modManagerReleases {
		t.Fatalf("the Mod Manager went to %q", to)
	}
	click("/gt4-re-specii/download/ios", human, 404)

	if _, err := db.Exec(`INSERT INTO ip_geo (ip, country, region, city) VALUES ('203.0.113.1', 'Japan', 'Tokyo', 'Tokyo');
		INSERT INTO page_views (path, ip, browser, os, device, referrer, is_bot) VALUES
			('/gt4-re-specii', '203.0.113.1', 'Firefox', 'Linux', 'Desktop', '', 0),
			('/mod-manager', '203.0.113.1', 'Chrome', 'Windows', 'Desktop', 'reddit.com', 0),
			('/mod-manager', '203.0.113.2', 'Safari', 'iOS', 'Mobile', '', 0),
			('/', '203.0.113.3', 'Bot / script', 'Other', 'Bot', '', 1);
		INSERT INTO page_views (path, ip, browser, os, device, viewed_at) VALUES ('/races', '203.0.113.4', 'Chrome', 'Linux', 'Desktop', datetime('now', '-40 days'));`); err != nil {
		t.Fatal(err)
	}
	s, err := BuildSummary(ctx, db, 30)
	if err != nil {
		t.Fatal(err)
	}
	if s.Views != 3 || s.Visitors != 2 || s.ViewsToday != 3 || s.VisitorsToday != 2 || s.BotViews != 1 || s.AllTimeViews != 4 {
		t.Fatalf("totals: %+v", s)
	}
	if len(s.Daily) != 1 || s.Daily[0].Views != 3 || s.Daily[0].Visitors != 2 {
		t.Fatalf("daily: %+v", s.Daily)
	}
	if len(s.Pages) != 2 || s.Pages[0] != (Count{"/mod-manager", 2}) {
		t.Fatalf("pages: %+v", s.Pages)
	}
	if len(s.Cities) != 2 || s.Cities[0] != (Count{"Tokyo, Japan", 2}) || s.Cities[1] != (Count{"Pending lookup", 1}) {
		t.Fatalf("cities: %+v", s.Cities)
	}
	if v := s.TopVisitors[0]; v.IP != "203.0.113.1" || v.Views != 2 || v.Browser != "Chrome" || v.Location != "Tokyo, Japan" {
		t.Fatalf("top visitor: %+v", v)
	}
	if len(s.Referrers) != 2 || len(s.Recent) != 4 || s.Recent[0].Path != "/races" || s.Recent[3].Location != "Tokyo, Japan" {
		t.Fatalf("referrers %+v, recent %+v", s.Referrers, s.Recent)
	}
	got := map[string]int64{}
	for _, d := range s.Downloads {
		got[d.Product+"/"+d.Platform] = d.Clicks
	}
	want := map[string]int64{"specii/windows": 2, "specii/linux": 0, "specii/android": 1, "specii/macos": 1,
		"specii/windows-vr": 1, "specii/oculus-vr": 1, "mod-manager/app": 1}
	if len(got) != len(want) {
		t.Fatalf("downloads: %v", got)
	}
	for k, n := range want {
		if got[k] != n {
			t.Fatalf("downloads %s = %d, want %d (all: %v)", k, got[k], n, got)
		}
	}
}
