package web

import (
	"database/sql"
	"encoding/json"
	_ "modernc.org/sqlite"
	"net/http"
	"net/http/httptest"
	"testing"

	"gtmodmanager/server/internal/database"
)

func TestLiveModCounts(t *testing.T) {
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	exec := func(query string) {
		t.Helper()
		if _, err := db.Exec(query); err != nil {
			t.Fatal(err)
		}
	}
	exec(`CREATE TABLE mods(id INTEGER PRIMARY KEY,game TEXT,status TEXT,name TEXT);
 CREATE TABLE mod_versions(id INTEGER PRIMARY KEY,mod_id INTEGER,status TEXT);
 CREATE TABLE mod_editor_state(mod_id INTEGER PRIMARY KEY,hidden INTEGER);
 INSERT INTO mods VALUES(1,'gt3r','pending','Car'),(2,'gt4r','approved','Car'),(3,'gt4r','approved','Nissan Skyline (GT4 Rebadged)');
 INSERT INTO mod_versions VALUES(1,1,'pending'),(2,2,'approved'),(5,3,'approved');`)
	mux := http.NewServeMux()
	if err := RegisterRoutes(mux, db, func(*http.Request) *database.User { return nil }); err != nil {
		t.Fatal(err)
	}
	check := func(gt3, gt4 int) {
		t.Helper()
		w := httptest.NewRecorder()
		r := httptest.NewRequest("GET", "/api/v1/mod-counts", nil)
		r.Header.Set("If-None-Match", "old")
		mux.ServeHTTP(w, r)
		if w.Code != 200 || w.Header().Get("Cache-Control") != "no-store" {
			t.Fatalf("response %d %v", w.Code, w.Header())
		}
		var got map[string]int
		if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
			t.Fatal(err)
		}
		if len(got) != 2 || got["gt3r"] != gt3 || got["gt4r"] != gt4 {
			t.Fatalf("counts %v want %d,%d", got, gt3, gt4)
		}
	}
	check(0, 1)
	exec(`UPDATE mods SET status='approved' WHERE id=1`)
	check(0, 1)
	exec(`UPDATE mod_versions SET status='approved' WHERE id=1`)
	check(1, 1)
	exec(`INSERT INTO mod_versions VALUES(3,1,'approved'),(4,1,'pending')`)
	check(1, 1)
	exec(`INSERT INTO mod_editor_state VALUES(1,1)`)
	check(0, 1)
	exec(`UPDATE mod_editor_state SET hidden=0`)
	check(1, 1)
	exec(`UPDATE mods SET status='rejected' WHERE id=1`)
	check(0, 1)
	exec(`UPDATE mods SET status='approved' WHERE id=1; UPDATE mod_versions SET status='rejected' WHERE mod_id=1`)
	check(0, 1)
	exec(`UPDATE mod_versions SET status='approved' WHERE id=1`)
	check(1, 1)
	exec(`DELETE FROM mod_versions WHERE mod_id=1`)
	check(0, 1)
	exec(`DELETE FROM mods WHERE id IN (2,3)`)
	check(0, 0)
	db.Close()
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, httptest.NewRequest("GET", "/api/v1/mod-counts", nil))
	if w.Code != 500 || w.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("failure response: %d %v", w.Code, w.Header())
	}
}
