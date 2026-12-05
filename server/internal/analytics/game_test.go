package analytics

import (
	"context"
	"database/sql"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"gtmodmanager/server/internal/web"
	_ "modernc.org/sqlite"
)

func TestGameViewsAndSiteBreakdown(t *testing.T) {
	db, err := sql.Open("sqlite", filepath.Join(t.TempDir(), "analytics.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	if _, err := db.Exec(Schema); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	index := filepath.Join(dir, "index.html")
	if err := os.WriteFile(index, []byte("local ISO launcher"), 0600); err != nil {
		t.Fatal(err)
	}
	rec := NewRecorder(db, false, 365)
	mux := http.NewServeMux()
	if err := web.RegisterGameRoutes(mux, dir); err != nil {
		t.Fatal(err)
	}
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("manager")) })
	mux.HandleFunc("GET /gt3/gt3r.wasm", func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("wasm")) })
	handler := rec.Middleware(mux)
	request := func(method, path, ua string, status int) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(method, "https://gtmods.privatedns.org"+path, nil)
		r.RemoteAddr = "127.0.0.1:1234"
		r.Header.Set("X-Forwarded-For", "203.0.113.7")
		r.Header.Set("User-Agent", ua)
		r.Header.Set("Referer", "https://www.example.com/game")
		r.Header.Set("If-Modified-Since", "Wed, 01 Jan 2031 00:00:00 GMT")
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		if w.Code != status {
			t.Fatalf("%s %s: %d, want %d", method, path, w.Code, status)
		}
		return w
	}
	human := "Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 Chrome/131.0.0.0 Safari/537.36"
	w := request("GET", "/gt3/?mute=1", human, 200)
	if w.Body.String() != "local ISO launcher" || w.Header().Get("Cache-Control") != "no-store" ||
		w.Header().Get("Cross-Origin-Opener-Policy") != "same-origin" ||
		w.Header().Get("Cross-Origin-Embedder-Policy") != "require-corp" {
		t.Fatalf("bad game response: %v", w)
	}
	request("GET", "/gt3/", human, 200)
	request("GET", "/", human, 200)
	request("GET", "/gt3/", "curl/8.0", 200)
	request("HEAD", "/gt3/", human, 200)
	w = request("GET", "/gt3/index.html?mute=1", human, 308)
	if w.Header().Get("Location") != "/gt3/?mute=1" {
		t.Fatal("alias lost game options")
	}
	request("GET", "/gt3/gt3r.wasm", human, 200)
	request("GET", "/gt3/missing", human, 404)
	if err := os.Remove(index); err != nil {
		t.Fatal(err)
	}
	request("GET", "/gt3/", human, 503)
	var pending []view
	for len(rec.queue) > 0 {
		pending = append(pending, <-rec.queue)
	}
	if len(pending) != 4 {
		t.Fatalf("recorded %d requests, want 4", len(pending))
	}
	for _, v := range pending {
		if v.ip != "203.0.113.7" || v.referrer != "example.com" {
			t.Fatalf("lost visitor metadata: %+v", v)
		}
	}
	rec.write(context.Background(), pending)
	if _, err := db.Exec(`INSERT INTO page_views(path,ip,browser,os,device,viewed_at) VALUES('/gt3/','203.0.113.8','Chrome','Linux','Desktop',datetime('now','-40 days'))`); err != nil {
		t.Fatal(err)
	}
	summary, err := BuildSummary(context.Background(), db, 30)
	if err != nil {
		t.Fatal(err)
	}
	if summary.Views != 3 || summary.Visitors != 1 || summary.BotViews != 1 || summary.AllTimeViews != 4 {
		t.Fatalf("wrong combined summary: %+v", summary)
	}
	sites := map[string]int64{}
	for _, site := range summary.Sites {
		sites[site.Label] = site.Views
	}
	if sites["GT3 Revisited Web"] != 2 || sites["GT Mod Manager"] != 1 {
		t.Fatalf("wrong site counts: %v", sites)
	}
	if len(summary.Pages) != 2 {
		t.Fatalf("assets or redirects counted as pages: %v", summary.Pages)
	}
}

func TestGameRouteConfiguration(t *testing.T) {
	if err := web.RegisterGameRoutes(http.NewServeMux(), ""); err != nil {
		t.Fatal(err)
	}
	if err := web.RegisterGameRoutes(http.NewServeMux(), t.TempDir()); err == nil {
		t.Fatal("missing game index accepted")
	}
}
