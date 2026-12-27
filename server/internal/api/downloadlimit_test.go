package api

import (
	"database/sql"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"gtmodmanager/server/internal/analytics"
	"gtmodmanager/server/internal/database"

	_ "modernc.org/sqlite"
)

func TestOneDownloadPerAddress(t *testing.T) {
	const size = 64 << 20 // more than the connection's buffers hold, so an unread download stays open
	dir := t.TempDir()
	db, err := sql.Open("sqlite", filepath.Join(dir, "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	if _, err := db.Exec(`
		CREATE TABLE mods (id INTEGER PRIMARY KEY, user_id INTEGER, name TEXT, status TEXT);
		CREATE TABLE mod_versions (id INTEGER PRIMARY KEY, mod_id INTEGER, version TEXT, filename TEXT, storage_path TEXT, size_bytes INTEGER, status TEXT);
		CREATE TABLE mod_editor_state (mod_id INTEGER, hidden INTEGER);
		CREATE TABLE mod_downloads (mod_id INTEGER PRIMARY KEY, downloads INTEGER);
		INSERT INTO mods VALUES (1, 1, 'Big pack', 'approved');
		INSERT INTO mod_versions VALUES (1, 1, '1.0', 'big.zip', 'mods/upload-1.zip', ?, 'approved'), (2, 1, '1.1', 'small.zip', 'mods/upload-2.zip', 4, 'approved');
	`+analytics.Schema, size); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(dir, "mods"), 0700); err != nil {
		t.Fatal(err)
	}
	for name, n := range map[string]int64{"upload-1.zip": size, "upload-2.zip": 4} {
		path := filepath.Join(dir, "mods", name)
		if err := os.WriteFile(path, nil, 0600); err != nil {
			t.Fatal(err)
		}
		if err := os.Truncate(path, n); err != nil {
			t.Fatal(err)
		}
	}
	api := &DownloadAPI{DB: db, DataDir: dir}
	api.limit.grace = 300 * time.Millisecond
	mux := http.NewServeMux()
	api.RegisterRoutes(mux)
	server := httptest.NewServer(mux)
	defer server.Close()

	get := func(path, address, accept string) *http.Response {
		t.Helper()
		req, err := http.NewRequest("GET", server.URL+path, nil)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("X-Forwarded-For", address)
		req.Header.Set("Accept", accept)
		req.Header.Set("User-Agent", "test-downloader/1")
		res, err := server.Client().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		return res
	}
	read := func(res *http.Response, want int) string {
		t.Helper()
		defer res.Body.Close()
		body, err := io.ReadAll(res.Body)
		if err != nil {
			t.Fatal(err)
		}
		if res.StatusCode != want {
			t.Fatalf("%s got %d, want %d", res.Request.URL, res.StatusCode, want)
		}
		return string(body)
	}
	const big, small, status = "/api/v1/versions/1/download", "/api/v1/versions/2/download", "/api/v1/downloads/status"

	first := get(big, "203.0.113.5", "*/*")
	if first.StatusCode != 200 {
		t.Fatal(first.Status)
	}
	if body := read(get(status, "203.0.113.5", "*/*"), 200); !strings.Contains(body, `"active":true`) {
		t.Fatal(body)
	}
	if body := read(get(small, "203.0.113.5", "*/*"), 429); !strings.Contains(body, `"error":"You can download one mod at a time.`) {
		t.Fatal(body)
	}
	page := get(small, "203.0.113.5", "text/html,*/*")
	if page.Header.Get("Content-Disposition") != "" || page.Header.Get("Retry-After") == "" {
		t.Fatal(page.Header)
	}
	if body := read(page, 429); !strings.Contains(body, "<h1>One download at a time</h1>") {
		t.Fatal(body)
	}
	read(get(small, "203.0.113.6", "*/*"), 200) // someone else

	// The first one is stopped while the next one waits, as when a phone hands a download to its download manager.
	api.limit.mu.Lock()
	api.limit.grace = 10 * time.Second
	api.limit.mu.Unlock()
	time.AfterFunc(200*time.Millisecond, func() { first.Body.Close() })
	read(get(small, "203.0.113.5", "*/*"), 200)
	if body := read(get(status, "203.0.113.5", "*/*"), 200); !strings.Contains(body, `"active":false`) {
		t.Fatal(body)
	}

	// A download that has sent nothing for a while gives its place up, and then stops.
	lost := get(big, "203.0.113.5", "*/*")
	defer lost.Body.Close()
	api.limit.mu.Lock()
	running := api.limit.active["203.0.113.5"]
	api.limit.mu.Unlock()
	for last := int64(0); last != running.moved.Load(); { // until the buffers are full
		last = running.moved.Load()
		time.Sleep(300 * time.Millisecond)
	}
	api.limit.mu.Lock()
	running.moved.Store(time.Now().Add(-2 * downloadStalled).UnixNano())
	api.limit.mu.Unlock()
	read(get(small, "203.0.113.5", "*/*"), 200)
	if n, err := io.Copy(io.Discard, lost.Body); err == nil {
		t.Fatalf("the replaced download went on to %d bytes", n)
	}

	var s *analytics.DownloadSummary
	for range 100 { // (the log is written once a download is over)
		if s, err = analytics.BuildDownloadSummary(t.Context(), db, 1); err != nil {
			t.Fatal(err)
		}
		if s.Downloads == 5 {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	// Two refusals within a minute are logged once.
	if s.Downloads != 5 || s.Complete != 3 || s.Refused != 1 || s.Addresses != 2 {
		t.Fatalf("%+v", s)
	}
	top := s.TopAddresses[0]
	if top.IP != "203.0.113.5" || top.Downloads != 4 || top.Files != 2 || top.Refused != 1 || top.Client != "test-downloader/1" {
		t.Fatalf("%+v", top)
	}
	if s.TopFiles[0].Label != "Big pack 1.0" || len(s.Recent) != 6 {
		t.Fatalf("%+v", s)
	}
	if _, err := json.Marshal(s); err != nil {
		t.Fatal(err)
	}

	// Finished downloads count: three whole ones, then the end of a resumed one, but not its middle, nor a bot's.
	for _, c := range []struct {
		byteRange, agent string
		want             int64
	}{{"bytes=2-", "Mozilla/5.0", 4}, {"bytes=1-2", "Mozilla/5.0", 4}, {"", "Googlebot/2.1", 4}} {
		req, _ := http.NewRequest("GET", server.URL+small, nil)
		req.Header.Set("X-Forwarded-For", "203.0.113.7")
		req.Header.Set("User-Agent", c.agent)
		if c.byteRange != "" {
			req.Header.Set("Range", c.byteRange)
		}
		res, err := server.Client().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		var n int64
		for range 25 { // (counted once the download is over)
			time.Sleep(20 * time.Millisecond)
			if err := db.QueryRow("SELECT downloads FROM mod_downloads WHERE mod_id = 1").Scan(&n); err != nil {
				t.Fatal(err)
			}
		}
		if n != c.want {
			t.Fatalf("%+v: %d downloads", c, n)
		}
	}
	// A counter that is lost starts again from the log; one that is there stays.
	if _, err := db.Exec("DELETE FROM mod_downloads"); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := database.MigrateModDownloads(t.Context(), db); err != nil {
			t.Fatal(err)
		}
		var n int64
		if err := db.QueryRow("SELECT downloads FROM mod_downloads WHERE mod_id = 1").Scan(&n); err != nil || n != 4 {
			t.Fatal(n, err) // (the log has the bot's too, not the resumed one)
		}
	}
}

func TestAddressKey(t *testing.T) {
	for address, want := range map[string]string{
		"203.0.113.5":           "203.0.113.5",
		"2001:db8:1:2:3:4:5:6":  "2001:db8:1:2::",
		"2001:db8:1:2:ffff::99": "2001:db8:1:2::",
	} {
		r := httptest.NewRequest("GET", "/", nil)
		r.RemoteAddr = "127.0.0.1:5000"
		r.Header.Set("X-Forwarded-For", address)
		if got := addressKey(r); got != want {
			t.Errorf("%s: %s, want %s", address, got, want)
		}
	}
}
