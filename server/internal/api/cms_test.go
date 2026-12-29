package api

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"gtmodmanager/server/internal/auth"
	"gtmodmanager/server/internal/database"
	"gtmodmanager/server/internal/web"
)

func TestCMSCatalogLifecycle(t *testing.T) {
	db, err := sql.Open("sqlite", filepath.Join(t.TempDir(), "cms.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	if _, err = db.Exec(testSchema + database.VersionPresentationSchema + database.PCSX2Schema + `ALTER TABLE mods ADD COLUMN updated_at DATETIME;`); err != nil {
		t.Fatal(err)
	}
	session := func(role string) string {
		id, err := database.CreateUser(context.Background(), db, role, role+"@example.com", "unused", role)
		if err != nil {
			t.Fatal(err)
		}
		token, hash, err := auth.GenerateSessionToken()
		if err != nil {
			t.Fatal(err)
		}
		if err = database.CreateSession(context.Background(), db, id, hash, time.Now().Add(time.Hour)); err != nil {
			t.Fatal(err)
		}
		return token
	}
	contributor, admin := session("contributor"), session("admin")
	if _, err = db.Exec(`INSERT INTO mods(id,user_id,name,slug,game,category,status) VALUES(1,1,'Original','original','gt4r','textures','approved'); INSERT INTO mod_versions(id,mod_id,version,filename,storage_path,size_bytes,sha256,status) VALUES(1,1,'1.0','original.zip','mods/original.zip',4,'immutable-hash','approved');`); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	if err = os.Mkdir(filepath.Join(dir, "mods"), 0700); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(dir, "mods/original.zip"), []byte("data"), 0600); err != nil {
		t.Fatal(err)
	}
	a := &CMSAPI{Auth: &AuthAPI{DB: db, PublicURL: "https://gtmods.example.com"}}
	mux := http.NewServeMux()
	a.RegisterRoutes(mux)
	(&DownloadAPI{DB: db, DataDir: dir}).RegisterRoutes(mux)
	if err = web.RegisterRoutes(mux, db, a.Auth.SessionUser); err != nil {
		t.Fatal(err)
	}
	request := func(method, path, token, origin, body string, want int) string {
		t.Helper()
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		if token != "" {
			r.AddCookie(&http.Cookie{Name: cookieName, Value: token})
		}
		if body != "" {
			r.Header.Set("Content-Type", "application/json")
			r.Header.Set("X-GTMods-CMS", "1")
			r.Header.Set("Origin", origin)
		}
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("%s %s: got %d want %d: %s", method, path, w.Code, want, w.Body.String())
		}
		return w.Body.String()
	}
	const origin = "https://gtmods.example.com"
	request("GET", "/admin/catalog", "", "", "", 404)
	request("GET", "/api/v1/admin/catalog", "", "", "", 401)
	request("GET", "/api/v1/admin/catalog", contributor, "", "", 403)
	request("GET", "/admin/catalog", admin, "", "", 200)
	request("PUT", "/api/v1/admin/catalog/1", admin, "https://evil.example", "{}", 403)
	request("PUT", "/api/v1/admin/catalog/1", admin, origin, `{"unknown":true}`, 400)
	body := `{"name":"Updated title","description":"<script>alert(1)</script> New description","category":"textures","hidden":false,"revision":0,"versions":[{"id":1,"version":"2.0","changelog":"New release notes","license":"MIT"}]}`
	request("PUT", "/api/v1/admin/catalog/1", admin, origin, body, 200)
	request("PUT", "/api/v1/admin/catalog/1", admin, origin, body, 409)
	details := request("GET", "/api/v1/mods/gt4r/original", "", "", "", 200)
	if !strings.Contains(details, "Updated title") || !strings.Contains(details, "2.0") || !strings.Contains(details, "MIT") || !strings.Contains(details, "immutable-hash") {
		t.Fatal(details)
	}
	page := request("GET", "/mods/gt4r/original", "", "", "", 200)
	if strings.Contains(page, "<script>alert(1)</script>") || !strings.Contains(page, "&lt;script&gt;") {
		t.Fatal("description is not escaped")
	}
	var storage, checksum, slug string
	if err = db.QueryRow(`SELECT v.storage_path,v.sha256,m.slug FROM mod_versions v JOIN mods m ON m.id=v.mod_id WHERE v.id=1`).Scan(&storage, &checksum, &slug); err != nil {
		t.Fatal(err)
	}
	if storage != "mods/original.zip" || checksum != "immutable-hash" || slug != "original" {
		t.Fatal("archive identity changed")
	}
	hidden := strings.ReplaceAll(strings.ReplaceAll(body, `"revision":0`, `"revision":1`), `"hidden":false`, `"hidden":true`)
	request("PUT", "/api/v1/admin/catalog/1", admin, origin, hidden, 200)
	request("GET", "/mods/gt4r/original", "", "", "", 404)
	request("GET", "/api/v1/versions/1/download", "", "", "", 404)
	catalog := request("GET", "/api/v1/mods", "", "", "", 200)
	if strings.Contains(catalog, "Updated title") {
		t.Fatal("hidden mod remains public")
	}
	restored := strings.ReplaceAll(body, `"revision":0`, `"revision":2`)
	request("PUT", "/api/v1/admin/catalog/1", admin, origin, restored, 200)
	request("GET", "/api/v1/versions/1/download", "", "", "", 200)
	foreign := strings.ReplaceAll(strings.ReplaceAll(body, `"revision":0`, `"revision":3`), `"id":1`, `"id":99`)
	request("PUT", "/api/v1/admin/catalog/1", admin, origin, foreign, 400)
	if history := request("GET", "/api/v1/admin/catalog-history?entity=mod&key=1", admin, "", "", 200); !strings.Contains(history, `"admin":"admin"`) || !strings.Contains(history, "Original") {
		t.Fatal(history)
	}
	category := `{"slug":"sound-packs","label":"Sound packs","sort_order":15,"active":true}`
	request("POST", "/api/v1/admin/categories", contributor, origin, category, 403)
	request("POST", "/api/v1/admin/categories", admin, origin, category, 200)
	request("POST", "/api/v1/admin/categories", admin, origin, category, 409)
	if ok, err := database.ValidCategory(context.Background(), db, "gt4r", "sound-packs"); err != nil || !ok {
		t.Fatal("new upload category not accepted", err)
	}
	if home := request("GET", "/mod-manager", "", "", "", 200); !strings.Contains(home, `href="/mod-manager?category=sound-packs"`) || !strings.Contains(home, `value="sound-packs"`) {
		t.Fatal("category not wired into filters and upload form")
	}
	rename := `{"slug":"sound-packs","label":"Audio collections","sort_order":8,"active":true,"revision":0}`
	request("PUT", "/api/v1/admin/categories/sound-packs", admin, origin, rename, 200)
	request("PUT", "/api/v1/admin/categories/sound-packs", admin, origin, rename, 409)
	custom := strings.ReplaceAll(strings.ReplaceAll(body, `"revision":0`, `"revision":3`), `"category":"textures"`, `"category":"sound-packs"`)
	request("PUT", "/api/v1/admin/catalog/1", admin, origin, custom, 200)
	if details = request("GET", "/api/v1/mods/gt4r/original", "", "", "", 200); !strings.Contains(details, `"category_label":"Audio collections"`) {
		t.Fatal(details)
	}
	retire := `{"slug":"sound-packs","label":"Audio collections","sort_order":8,"active":false,"revision":1}`
	request("PUT", "/api/v1/admin/categories/sound-packs", admin, origin, retire, 200)
	if ok, err := database.ValidCategory(context.Background(), db, "gt4r", "sound-packs"); err != nil || ok {
		t.Fatal("retired category accepts new uploads", err)
	}
	if home := request("GET", "/mod-manager", "", "", "", 200); !strings.Contains(home, `href="/mod-manager?category=sound-packs"`) || strings.Contains(home, `value="sound-packs"`) {
		t.Fatal("retired category not preserved for filtering")
	}
	if _, err = db.Exec(database.CMSSchema); err != nil {
		t.Fatal("migration not repeatable", err)
	}
	if ok, _ := database.ValidCategory(context.Background(), db, "gt4r", "sound-packs"); ok {
		t.Fatal("restart reactivated retired category")
	}
	var got cmsMod
	if err = json.Unmarshal([]byte(request("GET", "/api/v1/admin/catalog/1", admin, "", "", 200)), &got); err != nil || got.Revision != 4 {
		t.Fatal(got, err)
	}
	// A PCSX2 pack may be in any active category (its versions carry the format, not the category).
	if _, err = db.Exec(`INSERT INTO version_pcsx2(version_id,includes_dumps) VALUES(1,0)`); err != nil {
		t.Fatal(err)
	}
	moved := strings.ReplaceAll(strings.ReplaceAll(body, `"revision":0`, `"revision":4`), `"category":"textures"`, `"category":"liveries"`)
	request("PUT", "/api/v1/admin/catalog/1", admin, origin, moved, 200)
}
