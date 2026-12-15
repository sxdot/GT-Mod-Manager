package api

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"gtmodmanager/server/internal/auth"
	"gtmodmanager/server/internal/database"

	_ "modernc.org/sqlite"
)

const speciiOrigin = "https://gtmods.site"

func speciiServer(t *testing.T) (*http.ServeMux, *sql.DB) {
	t.Helper()
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	db.SetMaxOpenConns(1)
	if _, err := db.Exec(`CREATE TABLE users (id INTEGER PRIMARY KEY, username TEXT, email TEXT, password_hash TEXT, role TEXT, created_at DATETIME DEFAULT CURRENT_TIMESTAMP);
		CREATE TABLE sessions (token_hash TEXT PRIMARY KEY, user_id INTEGER, expires_at DATETIME);
		INSERT INTO users (id, username, email, password_hash, role) VALUES (1, 'boss', 'b@example.com', '', 'admin'), (2, 'user', 'u@example.com', '', 'contributor');` +
		database.SpecIITimesSchema); err != nil {
		t.Fatal(err)
	}
	for id, token := range map[int64]string{1: "admin-token", 2: "user-token"} {
		if err := database.CreateSession(t.Context(), db, id, auth.HashSessionToken(token), time.Now().Add(time.Hour)); err != nil {
			t.Fatal(err)
		}
	}
	mux := http.NewServeMux()
	(&SpecIITimesAPI{Auth: &AuthAPI{DB: db, PublicURL: speciiOrigin}, Key: "secret"}).RegisterRoutes(mux)
	return mux, db
}

func speciiPost(mux http.Handler, key, player, name, course, car string, ms int, disc string) *httptest.ResponseRecorder {
	body, _ := json.Marshal(map[string]any{"player": player, "name": name, "disc": disc, "course": course, "car": car, "time_ms": ms, "version": "0.9.9"})
	r := httptest.NewRequest("POST", "/api/v1/specii/times", strings.NewReader(string(body)))
	r.Header.Set("X-SpecII-Key", key)
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, r)
	return w
}

func speciiGet(t *testing.T, mux http.Handler, query string) []database.SpecIITime {
	t.Helper()
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, httptest.NewRequest("GET", "/api/v1/specii/times"+query, nil))
	var out struct{ Times []database.SpecIITime }
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &out) != nil {
		t.Fatalf("board %s: %d %s", query, w.Code, w.Body)
	}
	return out.Times
}

func TestSpecIITimes(t *testing.T) {
	mux, _ := speciiServer(t)
	disc := database.SpecIIDiscs[0]
	const gt500, rally = "calsonic_gtr_00", "impreza_wrc_01"
	player := func(i int) string { return fmt.Sprintf("%032x", i) }

	if w := speciiPost(mux, "wrong", player(1), "A", "tsukuba", gt500, 60000, disc); w.Code != 404 {
		t.Fatalf("a wrong key was answered %d", w.Code)
	}
	for _, bad := range []*httptest.ResponseRecorder{
		speciiPost(mux, "secret", "short", "A", "tsukuba", gt500, 60000, disc),
		speciiPost(mux, "secret", player(1), " ", "tsukuba", gt500, 60000, disc),
		speciiPost(mux, "secret", player(1), "A", "nowhere", gt500, 60000, disc),
		speciiPost(mux, "secret", player(1), "A", "tsukuba", "a_mod_car", 60000, disc),
		speciiPost(mux, "secret", player(1), "A", "tsukuba", gt500, 12, disc),
		speciiPost(mux, "secret", player(1), "A", "tsukuba", gt500, 60000, "gt4:0000000000000000"),
	} {
		if bad.Code != 400 && bad.Code != 422 {
			t.Fatalf("bad submission answered %d %s", bad.Code, bad.Body)
		}
	}
	for i := 1; i <= 25; i++ {
		if w := speciiPost(mux, "secret", player(i), fmt.Sprintf("Racer%d", i), "tsukuba", gt500, 60000+i, disc); w.Code != 200 ||
			!strings.Contains(w.Body.String(), fmt.Sprintf(`"rank":%d`, i)) {
			t.Fatalf("submission %d: %d %s", i, w.Code, w.Body)
		}
	}
	speciiPost(mux, "secret", player(30), "R", "tsukuba", rally, 70000, disc)
	speciiPost(mux, "secret", player(30), "R", "suzuka", rally, 130000, disc)

	if got := speciiGet(t, mux, "?course=tsukuba"); len(got) != 20 || got[0].Player != "Racer1" || got[19].Rank != 20 {
		t.Fatalf("top 20: %+v", got)
	}
	if got := speciiGet(t, mux, "?course=tsukuba&class=rally"); len(got) != 1 || got[0].Player != "R" || got[0].Rank != 1 {
		t.Fatalf("by class: %+v", got)
	}
	if got := speciiGet(t, mux, "?course=tsukuba&drivetrain=4WD"); len(got) != 1 || got[0].Car != rally {
		t.Fatalf("by drivetrain: %+v", got)
	}
	if got := speciiGet(t, mux, ""); len(got) != 2 || got[0].Course != "suzuka" || got[1].Player != "Racer1" {
		t.Fatalf("every track: %+v", got)
	}
	if w := speciiPost(mux, "secret", player(40), "player1", "tsukuba", gt500, 50000, disc); w.Code != 422 {
		t.Fatalf("the default name was answered %d", w.Code)
	}
	// The same time again (a packet sent twice) is as good as saved; a slower one is not and changes nothing.
	if w := speciiPost(mux, "secret", player(1), "Racer1", "tsukuba", gt500, 60001, disc); !strings.Contains(w.Body.String(), `"saved":true`) {
		t.Fatalf("the same time: %s", w.Body)
	}
	if w := speciiPost(mux, "secret", player(1), "Racer1", "tsukuba", gt500, 65000, disc); !strings.Contains(w.Body.String(), `"saved":false`) {
		t.Fatalf("a slower time: %s", w.Body)
	}
	// The name is the player, from any of their devices and in any letter case.
	if w := speciiPost(mux, "secret", player(99), "RACER9", "tsukuba", gt500, 59000, disc); !strings.Contains(w.Body.String(), `"rank":1`) {
		t.Fatalf("a faster time: %s", w.Body)
	}
	if got := speciiGet(t, mux, "?course=tsukuba"); len(got) != 20 || got[0].Player != "RACER9" || got[1].TimeMS != 60001 {
		t.Fatalf("after a better time: %+v", got[:2])
	}
}

func TestSpecIITimeRemoval(t *testing.T) {
	mux, _ := speciiServer(t)
	disc, cheat := database.SpecIIDiscs[0], strings.Repeat("ab", 16)
	speciiPost(mux, "secret", cheat, "Cheat", "tsukuba", "calsonic_gtr_00", 20000, disc)
	speciiPost(mux, "secret", cheat, "Cheat", "suzuka", "calsonic_gtr_00", 20000, disc)
	id := speciiGet(t, mux, "?course=tsukuba")[0].ID
	remove := func(token, origin, query string) int {
		r := httptest.NewRequest("DELETE", fmt.Sprintf("/api/v1/admin/specii/times/%d%s", id, query), nil)
		r.Header.Set("Origin", origin)
		if token != "" {
			r.AddCookie(&http.Cookie{Name: cookieName, Value: token})
		}
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		return w.Code
	}
	if a, b, c := remove("", speciiOrigin, ""), remove("user-token", speciiOrigin, ""), remove("admin-token", "https://evil.example", ""); a != 401 || b != 403 || c != 403 {
		t.Fatalf("removal without the right: %d %d %d", a, b, c)
	}
	if code := remove("admin-token", speciiOrigin, "?ban=1"); code != 200 {
		t.Fatalf("ban: %d", code)
	}
	if got := speciiGet(t, mux, ""); len(got) != 0 {
		t.Fatalf("times left after the ban: %+v", got)
	}
	if w := speciiPost(mux, "secret", cheat, "Cheat", "tsukuba", "calsonic_gtr_00", 20000, disc); w.Code != 422 {
		t.Fatalf("a banned player's time: %d", w.Code)
	}
}
