package api

import (
	"context"
	"database/sql"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"gtmodmanager/server/internal/auth"
	"gtmodmanager/server/internal/database"
)

func TestCMSPrivateAndDelete(t *testing.T) {
	ctx, dir := context.Background(), t.TempDir()
	db, err := sql.Open("sqlite", filepath.Join(dir, "cms.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	if _, err = db.Exec(`PRAGMA foreign_keys=ON;` + testSchema + database.VersionPresentationSchema + database.PCSX2Schema + `
		ALTER TABLE mods ADD COLUMN updated_at DATETIME;
		CREATE TABLE moderation_decisions (
			version_id INTEGER PRIMARY KEY REFERENCES mod_versions(id),
			admin_id INTEGER NOT NULL REFERENCES users(id), decision TEXT NOT NULL
		);` + database.ModerationFeedbackSchema); err != nil {
		t.Fatal(err)
	}
	session := func(name, role string) string {
		id, err := database.CreateUser(ctx, db, name, name+"@example.com", "unused", role)
		if err != nil {
			t.Fatal(err)
		}
		token, hash, err := auth.GenerateSessionToken()
		if err != nil {
			t.Fatal(err)
		}
		if err = database.CreateSession(ctx, db, id, hash, time.Now().Add(time.Hour)); err != nil {
			t.Fatal(err)
		}
		return token
	}
	owner, other, admin := session("owner", "contributor"), session("other", "contributor"), session("boss", "admin")
	if _, err = db.Exec(`
		INSERT INTO mods(id,user_id,name,slug,game,category,status) VALUES
			(1,1,'Mine','mine','gt4r','cars','approved'),(2,1,'Keep','keep','gt4r','cars','approved');
		INSERT INTO mod_versions(id,mod_id,version,filename,storage_path,size_bytes,sha256,status) VALUES
			(1,1,'1.0','mine.zip','mods/upload-1.zip',4,'a','approved'),
			(2,1,'1.1','mine.zip','mods/upload-2.zip',4,'b','rejected'),
			(3,2,'1.0','keep.zip','mods/upload-3.zip',4,'c','approved');
		INSERT INTO version_presentation VALUES(1,'MIT','mods/upload-1.jpg',4),(3,'MIT',NULL,0);
		INSERT INTO version_screenshots VALUES(1,2,'mods/upload-9.jpg',4);
		INSERT INTO version_pcsx2 VALUES(1,0);
		INSERT INTO moderation_decisions VALUES(2,3,'rejected');
		INSERT INTO moderation_feedback VALUES(2,'no');
		INSERT INTO mod_editor_state(mod_id,hidden) VALUES(1,1);`); err != nil {
		t.Fatal(err)
	}
	if err = os.Mkdir(filepath.Join(dir, "mods"), 0700); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"upload-1.zip", "upload-2.zip", "upload-3.zip", "upload-1.jpg", "upload-9.jpg"} {
		if err = os.WriteFile(filepath.Join(dir, "mods", name), []byte("data"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	const origin = "https://gtmods.example.com"
	authAPI := &AuthAPI{DB: db, PublicURL: origin}
	mux := http.NewServeMux()
	authAPI.RegisterRoutes(mux)
	(&CMSAPI{Auth: authAPI, DataDir: dir}).RegisterRoutes(mux)
	(&DownloadAPI{Auth: authAPI, DB: db, DataDir: dir}).RegisterRoutes(mux)
	request := func(method, path, token, from, body string, want int) string {
		t.Helper()
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		if token != "" {
			r.AddCookie(&http.Cookie{Name: cookieName, Value: token})
		}
		if body != "" {
			r.Header.Set("Content-Type", "application/json")
			r.Header.Set("X-GTMods-CMS", "1")
			r.Header.Set("Origin", from)
		}
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("%s %s: got %d want %d: %s", method, path, w.Code, want, w.Body.String())
		}
		return w.Body.String()
	}

	// Private: only the owner and administrators reach the files.
	for _, path := range []string{"/api/v1/versions/1/download", "/api/v1/versions/1/screenshot"} {
		request("GET", path, "", "", "", 404)
		request("GET", path, other, "", "", 404)
		request("GET", path, "not-a-session", "", "", 404)
		request("GET", path, owner, "", "", 200)
		request("GET", path, admin, "", "", 200)
	}
	request("GET", "/api/v1/versions/2/download", owner, "", "", 404) // rejected stays unavailable
	request("GET", "/api/v1/versions/3/download", "", "", "", 200)
	request("GET", "/api/v1/mods/gt4r/mine", "", "", "", 404)
	if strings.Contains(request("GET", "/api/v1/mods", "", "", "", 200), "Mine") {
		t.Fatal("private mod is in the catalog")
	}
	if !strings.Contains(request("GET", "/api/v1/me/submissions", owner, "", "", 200), `"private":true`) {
		t.Fatal("owner is not told the mod is private")
	}

	// Delete: administrators only, with the exact title and current revision.
	const path, good = "/api/v1/admin/catalog/1", `{"name":"Mine","revision":0}`
	request("DELETE", path, "", origin, good, 401)
	request("DELETE", path, owner, origin, good, 403)
	request("DELETE", path, admin, "https://evil.example", good, 403)
	request("DELETE", path, admin, origin, `{"name":"mine","revision":0}`, 400)
	request("DELETE", path, admin, origin, `{"name":"Mine","revision":7}`, 409)
	request("DELETE", "/api/v1/admin/catalog/99", admin, origin, good, 404)
	request("GET", "/api/v1/versions/1/download", owner, "", "", 200) // refused attempts changed nothing
	checkBuckets := inTwoBuckets(t, db, "mods/upload-1.zip", "mods/upload-2.zip", "mods/upload-3.zip")
	checkBuckets("mods/upload-1.zip", "mods/upload-2.zip", "mods/upload-3.zip")
	request("DELETE", path, admin, origin, good, 200)
	checkBuckets("mods/upload-3.zip")
	request("DELETE", path, admin, origin, good, 404)
	request("GET", "/api/v1/versions/1/download", admin, "", "", 404)
	request("GET", "/api/v1/versions/3/download", "", "", "", 200)

	left, err := os.ReadDir(filepath.Join(dir, "mods"))
	if err != nil || len(left) != 1 || left[0].Name() != "upload-3.zip" {
		t.Fatal("wrong files left", left, err)
	}
	for table, want := range map[string]int{"mods": 1, "mod_versions": 1, "version_presentation": 1, "version_screenshots": 0,
		"version_pcsx2": 0, "moderation_decisions": 0, "moderation_feedback": 0, "mod_editor_state": 0} {
		var n int
		if err = db.QueryRow("SELECT COUNT(*) FROM " + table).Scan(&n); err != nil || n != want {
			t.Fatal(table, n, want, err)
		}
	}
	if h := request("GET", "/api/v1/admin/catalog-history?entity=mod&key=1", admin, "", "", 200); !strings.Contains(h, `"deleted":true`) || !strings.Contains(h, "Mine") {
		t.Fatal(h)
	}
}
