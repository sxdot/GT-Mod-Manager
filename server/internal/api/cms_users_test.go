package api

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"gtmodmanager/server/internal/auth"
	"gtmodmanager/server/internal/database"
)

func TestCMSTrustedUsers(t *testing.T) {
	db, err := sql.Open("sqlite", filepath.Join(t.TempDir(), "users.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	if _, err = db.Exec(`PRAGMA foreign_keys=ON;` + testSchema); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	account := func(name, role string) (int64, string) {
		t.Helper()
		id, err := database.CreateUser(ctx, db, name, name+"@example.invalid", "unused", role)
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
		return id, token
	}
	driver, driverToken := account("Driver", "contributor")
	moderator, moderatorToken := account("Helper", "contributor")
	_, adminToken := account("Boss", "admin")
	if _, err = db.Exec(`UPDATE users SET moderator=1 WHERE id=?`, moderator); err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec(`INSERT INTO mods(id,user_id,name,slug,game,category) VALUES(1,?,'Car','car','gt4r','cars');
		INSERT INTO mod_versions(mod_id,version,filename,storage_path,size_bytes,sha256) VALUES(1,'1.0','a.zip','mods/a.zip',1,'')`, driver); err != nil {
		t.Fatal(err)
	}

	const origin = "https://gtmods.example.com"
	mux := http.NewServeMux()
	(&CMSAPI{Auth: &AuthAPI{DB: db, PublicURL: origin}}).RegisterRoutes(mux)
	request := func(method, path, token, from, body string, want int) []byte {
		t.Helper()
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		if token != "" {
			r.AddCookie(&http.Cookie{Name: cookieName, Value: token})
		}
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Origin", from)
		r.Header.Set("X-GTMods-CMS", "1")
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("%s %s %s: got %d want %d: %s", method, path, body, w.Code, want, w.Body.String())
		}
		return w.Body.Bytes()
	}
	type page struct {
		Users []cmsUser `json:"users"`
		Next  string    `json:"next"`
	}
	list := func(query string) page {
		t.Helper()
		var p page
		raw := request("GET", "/api/v1/admin/users"+query, adminToken, origin, "", 200)
		if err := json.Unmarshal(raw, &p); err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(raw), "example.invalid") {
			t.Fatal("the list gives email addresses")
		}
		return p
	}
	path := fmt.Sprintf("/api/v1/admin/users/%d", driver)

	// Only an administrator, from the site's own page: not even a moderator, nor the user.
	for token, want := range map[string]int{"": 401, driverToken: 403, moderatorToken: 403} {
		request("GET", "/api/v1/admin/users", token, origin, "", want)
		request("PUT", path, token, origin, `{"trusted":true}`, want)
	}
	request("PUT", path, adminToken, "https://evil.example", `{"trusted":true}`, 403)
	request("PUT", path, adminToken, origin, `{}`, 400)
	request("PUT", path, adminToken, origin, `{"trusted":true,"role":"admin"}`, 400)
	request("PUT", "/api/v1/admin/users/999", adminToken, origin, `{"trusted":true}`, 404)
	if trusted, err := database.IsTrusted(ctx, db, driver); err != nil || trusted {
		t.Fatal("a refused request changed the user", err)
	}

	if p := list(""); len(p.Users) != 0 {
		t.Fatalf("nobody is trusted yet: %+v", p)
	}
	if p := list("?q=dRIV"); len(p.Users) != 1 || p.Users[0].Username != "Driver" || p.Users[0].Trusted || p.Users[0].Mods != 1 || p.Users[0].Pending != 1 {
		t.Fatalf("search: %+v", p)
	}
	request("PUT", path, adminToken, origin, `{"trusted":true}`, 200)
	request("PUT", path, adminToken, origin, `{"trusted":true}`, 200) // nothing to change
	if p := list(""); len(p.Users) != 1 || !p.Users[0].Trusted {
		t.Fatalf("trusted users: %+v", p)
	}
	var waiting string
	if err := db.QueryRow(`SELECT status FROM mod_versions`).Scan(&waiting); err != nil || waiting != "pending" {
		t.Fatal("the waiting upload changed", waiting, err)
	}
	request("PUT", path, adminToken, origin, `{"trusted":false}`, 200)
	if p := list(""); len(p.Users) != 0 {
		t.Fatalf("no longer trusted: %+v", p)
	}
	var changes []struct {
		Admin string
		After struct{ Trusted bool }
	}
	if err := json.Unmarshal(request("GET", fmt.Sprintf("/api/v1/admin/catalog-history?entity=user&key=%d", driver), adminToken, origin, "", 200), &changes); err != nil {
		t.Fatal(err)
	}
	if len(changes) != 2 || changes[0].Admin != "Boss" || changes[0].After.Trusted || !changes[1].After.Trusted {
		t.Fatalf("history: %+v", changes)
	}

	for i := 0; i < 60; i++ {
		if _, err := db.Exec(`INSERT INTO users(username,email,password_hash,role,trusted) VALUES(?,?,'','contributor',1)`, fmt.Sprintf("many%02d", i), fmt.Sprint(i)); err != nil {
			t.Fatal(err)
		}
	}
	p := list("")
	rest := list("?after=" + p.Next)
	if len(p.Users) != 50 || p.Next != "many49" || len(rest.Users) != 10 || rest.Users[0].Username != "many50" || rest.Next != "" {
		t.Fatalf("pages: %d %q %+v", len(p.Users), p.Next, rest)
	}
}
