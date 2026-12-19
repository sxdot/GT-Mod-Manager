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
	if _, err := db.Exec(`CREATE TABLE users (id INTEGER PRIMARY KEY, username TEXT, email TEXT, password_hash TEXT, role TEXT, moderator INTEGER NOT NULL DEFAULT 0, created_at DATETIME DEFAULT CURRENT_TIMESTAMP);
		CREATE TABLE sessions (token_hash TEXT PRIMARY KEY, user_id INTEGER, expires_at DATETIME);
		INSERT INTO users (id, username, email, password_hash, role) VALUES (1, 'boss', 'b@example.com', '', 'admin'), (2, 'user', 'u@example.com', '', 'contributor');
		INSERT INTO users (id, username, email, password_hash, role, moderator) VALUES (3, 'mod', 'm@example.com', '', 'contributor', 1);` +
		database.SpecIITimesSchema); err != nil {
		t.Fatal(err)
	}
	for id, token := range map[int64]string{1: "admin-token", 2: "user-token", 3: "moderator-token"} {
		if err := database.CreateSession(t.Context(), db, id, auth.HashSessionToken(token), time.Now().Add(time.Hour)); err != nil {
			t.Fatal(err)
		}
	}
	if err := database.MigrateSpecIITimes(t.Context(), db); err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	(&SpecIITimesAPI{Auth: &AuthAPI{DB: db, PublicURL: speciiOrigin}, Key: "secret", BuildKeys: [][]byte{speciiBuildKey},
		Now: func() time.Time { return speciiNow }}).RegisterRoutes(mux)
	return mux, db
}

var (
	speciiNow      = time.Date(2026, 12, 17, 12, 0, 0, 0, time.UTC)
	speciiBuildKey = []byte("official-build-key-for-tests")
	speciiNonces   = 0
)

// speciiLap is an upload as an official build sends it: a race ticket from an hour ago, the run's laps, signed.
type speciiLap struct {
	key, player, name, disc, course, car string
	ms                                   int64
	laps                                 []int64
	ticket, signature                    string
	signKey                              []byte
	tune                                 int
}

func (l speciiLap) post(mux http.Handler) *httptest.ResponseRecorder {
	if l.laps == nil {
		l.laps = []int64{l.ms + 1500, l.ms}
	}
	if l.ticket == "" {
		speciiNonces++
		l.ticket = SpecIITicket("secret", l.player, l.course, l.car, speciiNow.Add(-time.Hour), fmt.Sprintf("%032x", speciiNonces))
	}
	if l.signature == "" {
		if l.signKey == nil {
			l.signKey = speciiBuildKey
		}
		l.signature = SpecIILapSignature(l.signKey, l.player, l.name, l.disc, l.course, l.car, l.ms, l.laps, "0.9.9", l.ticket, l.tune)
	}
	body, _ := json.Marshal(map[string]any{"player": l.player, "name": l.name, "disc": l.disc, "course": l.course, "car": l.car,
		"time_ms": l.ms, "version": "0.9.9", "laps": l.laps, "ticket": l.ticket, "signature": l.signature, "tune": l.tune})
	r := httptest.NewRequest("POST", "/api/v1/specii/times", strings.NewReader(string(body)))
	r.Header.Set("X-SpecII-Key", l.key)
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, r)
	return w
}

func speciiPost(mux http.Handler, key, player, name, course, car string, ms int, disc string) *httptest.ResponseRecorder {
	return speciiLap{key: key, player: player, name: name, disc: disc, course: course, car: car, ms: int64(ms)}.post(mux)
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
	disc := "gt4:20cef37740c50897"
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
		speciiPost(mux, "secret", player(1), "A", "tsukuba", gt500, 60000, "gt4-us"),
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
	disc, cheat := "gt4:20cef37740c50897", strings.Repeat("ab", 16)
	speciiPost(mux, "secret", cheat, "Cheat", "tsukuba", "calsonic_gtr_00", 60000, disc)
	speciiPost(mux, "secret", cheat, "Cheat", "suzuka", "calsonic_gtr_00", 130000, disc)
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
	held := func(token string) int {
		r := httptest.NewRequest("GET", "/api/v1/admin/specii/held", nil)
		r.AddCookie(&http.Cookie{Name: cookieName, Value: token})
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		return w.Code
	}
	if a, b := held("user-token"), held("moderator-token"); a != 403 || b != 200 {
		t.Fatalf("held times for a contributor and a moderator: %d %d", a, b)
	}
	// a moderator may ban, as an administrator may
	if code := remove("moderator-token", speciiOrigin, "?ban=1"); code != 200 {
		t.Fatalf("ban: %d", code)
	}
	if got := speciiGet(t, mux, ""); len(got) != 0 {
		t.Fatalf("times left after the ban: %+v", got)
	}
	if w := speciiPost(mux, "secret", cheat, "Cheat", "tsukuba", "calsonic_gtr_00", 60000, disc); w.Code != 422 {
		t.Fatalf("a banned player's time: %d", w.Code)
	}
}

func TestSpecIITimeChecks(t *testing.T) {
	mux, _ := speciiServer(t)
	disc, gt500 := "gt4:20cef37740c50897", "calsonic_gtr_00"
	lap := func() speciiLap {
		return speciiLap{key: "secret", player: strings.Repeat("c", 32), name: "Checker", disc: disc, course: "tsukuba", car: gt500, ms: 60000}
	}
	refused := func(what string, l speciiLap, want string) {
		t.Helper()
		if w := l.post(mux); w.Code != 422 || !strings.Contains(w.Body.String(), want) {
			t.Fatalf("%s: %d %s", what, w.Code, w.Body)
		}
	}
	ticket := func(issued time.Time, course string) string {
		speciiNonces++
		return SpecIITicket("secret", strings.Repeat("c", 32), course, gt500, issued, fmt.Sprintf("%032x", speciiNonces))
	}
	l := lap()
	l.ticket, l.signature = "none", "x"
	refused("no ticket", l, "no valid ticket")
	l = lap()
	l.ticket = ticket(speciiNow.Add(-time.Hour), "suzuka")
	refused("another track's ticket", l, "no valid ticket")
	l = lap()
	l.ticket = SpecIITicket("guessed", l.player, l.course, l.car, speciiNow.Add(-time.Hour), strings.Repeat("d", 32))
	refused("a ticket not the directory's", l, "no valid ticket")
	l = lap()
	l.ticket = ticket(speciiNow.Add(-25*time.Hour), "tsukuba")
	refused("an old ticket", l, "no valid ticket")
	l = lap()
	l.ticket = ticket(speciiNow.Add(-100*time.Second), "tsukuba")
	refused("laps longer than the race", l, "longer than the race")
	l = lap()
	l.signKey = []byte("a key of my own")
	refused("a build of one's own", l, "official builds")
	l = lap()
	l.laps = []int64{61000, 62000}
	refused("a best lap not run", l, "not one of the run's laps")
	l = lap()
	l.laps = []int64{60000, 5}
	refused("a lap out of range", l, "out of range")
	l = lap()
	l.ms, l.laps = 14000, []int64{14000} // (544 km/h at Tsukuba)
	refused("an impossible speed", l, "that fast")

	// A ticket is good for one time; the same upload again (a packet sent twice) gets the same answer.
	l = lap()
	l.ticket = ticket(speciiNow.Add(-time.Hour), "tsukuba")
	if w := l.post(mux); w.Code != 200 || !strings.Contains(w.Body.String(), `"saved":true`) {
		t.Fatalf("a good lap: %d %s", w.Code, w.Body)
	}
	if w := l.post(mux); w.Code != 200 || !strings.Contains(w.Body.String(), `"saved":true`) {
		t.Fatalf("the same upload again: %d %s", w.Code, w.Body)
	}
	l.ms, l.laps, l.signature = 59000, []int64{59000}, ""
	refused("a used ticket", l, "already uploaded")

	// Far under the record, or too fast on average: held, shown nowhere until an administrator approves it.
	jump := lap()
	jump.player, jump.name, jump.ms = strings.Repeat("e", 32), "Jumper", 55000
	held := lap()
	held.player, held.name, held.course, held.ms = strings.Repeat("f", 32), "Oval", "oval", 25000 // (2421 m: 349 km/h)
	for _, x := range []speciiLap{jump, held} {
		if w := x.post(mux); w.Code != 200 || !strings.Contains(w.Body.String(), `"held":true`) {
			t.Fatalf("not held: %d %s", w.Code, w.Body)
		}
	}
	if got := speciiGet(t, mux, "?course=tsukuba"); len(got) != 1 || got[0].Player != "Checker" || got[0].Laps != "" {
		t.Fatalf("a held time is shown, or the laps to the public: %+v", got)
	}
	call := func(method, path, token string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, path, nil)
		r.Header.Set("Origin", speciiOrigin)
		if token != "" {
			r.AddCookie(&http.Cookie{Name: cookieName, Value: token})
		}
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		return w
	}
	if w := call("GET", "/api/v1/admin/specii/held", "user-token"); w.Code != 403 {
		t.Fatalf("held times to a non-administrator: %d", w.Code)
	}
	w := call("GET", "/api/v1/admin/specii/held", "admin-token")
	var list struct{ Times []database.SpecIIHeldTime }
	if json.Unmarshal(w.Body.Bytes(), &list) != nil || len(list.Times) != 2 || list.Times[0].Laps != "56500,55000" || !strings.Contains(list.Times[0].Reason, "record") ||
		list.Times[0].ElapsedMS != 3600000 || !strings.Contains(list.Times[1].Reason, "km/h") {
		t.Fatalf("held: %s", w.Body)
	}
	if w := call("POST", fmt.Sprintf("/api/v1/admin/specii/held/%d/approve", list.Times[0].ID), "admin-token"); w.Code != 200 {
		t.Fatalf("approve: %d %s", w.Code, w.Body)
	}
	if w := call("DELETE", fmt.Sprintf("/api/v1/admin/specii/held/%d?ban=1", list.Times[1].ID), "admin-token"); w.Code != 200 {
		t.Fatalf("reject: %d %s", w.Code, w.Body)
	}
	if got := speciiGet(t, mux, "?course=tsukuba"); len(got) != 2 || got[0].Player != "Jumper" {
		t.Fatalf("after approval: %+v", got)
	}
	if w := call("GET", "/api/v1/specii/times?course=tsukuba", "admin-token"); !strings.Contains(w.Body.String(), `"laps":"56500,55000"`) {
		t.Fatalf("an administrator sees no laps: %s", w.Body)
	}
	if w := held.post(mux); w.Code != 422 {
		t.Fatalf("the rejected and banned player: %d", w.Code)
	}
}

func TestSpecIIStockAndTuned(t *testing.T) {
	mux, db := speciiServer(t)
	lap := speciiLap{key: "secret", player: strings.Repeat("a", 32), name: "Tuner", disc: "gt4:20cef37740c50897", course: "tsukuba", car: "calsonic_gtr_00", ms: 62000}
	if w := lap.post(mux); w.Code != 200 {
		t.Fatalf("stock: %d %s", w.Code, w.Body)
	}
	// A tuned lap is an entry of its own: it does not replace the stock one, and a tuned lap is held only against tuned ones.
	tuned := lap
	tuned.ms, tuned.tune = 59000, database.SpecIITuneParts|database.SpecIITuneSetup
	if w := tuned.post(mux); w.Code != 200 || !strings.Contains(w.Body.String(), `"saved":true`) {
		t.Fatalf("tuned: %d %s", w.Code, w.Body)
	}
	if got := speciiGet(t, mux, "?course=tsukuba"); len(got) != 2 || got[0].Tune != 3 || got[1].Tune != 0 {
		t.Fatalf("both: %+v", got)
	}
	if got := speciiGet(t, mux, "?course=tsukuba&tune=stock"); len(got) != 1 || got[0].TimeMS != 62000 {
		t.Fatalf("stock only: %+v", got)
	}
	if got := speciiGet(t, mux, "?course=tsukuba&tune=tuned"); len(got) != 1 || got[0].TimeMS != 59000 {
		t.Fatalf("tuned only: %+v", got)
	}
	// A tuning claimed that the signature does not cover is refused.
	forged := lap
	forged.ms, forged.signature = 61000, SpecIILapSignature(speciiBuildKey, lap.player, lap.name, lap.disc, lap.course, lap.car, 61000, []int64{62500, 61000}, "0.9.9", "x", 4)
	if w := forged.post(mux); w.Code != 422 {
		t.Fatalf("a signature over other fields: %d", w.Code)
	}
	// A first version's table becomes this one's, its times kept as stock times.
	if _, err := db.Exec(`DROP TABLE specii_times; CREATE TABLE specii_times (id INTEGER PRIMARY KEY AUTOINCREMENT, player_hash TEXT NOT NULL,
		player_name TEXT NOT NULL COLLATE NOCASE, course TEXT NOT NULL, car TEXT NOT NULL, time_ms INTEGER NOT NULL, disc TEXT NOT NULL,
		game_version TEXT NOT NULL DEFAULT '', set_at INTEGER NOT NULL, UNIQUE(player_name, course, car));
		INSERT INTO specii_times (player_hash, player_name, course, car, time_ms, disc, set_at) VALUES ('h', 'Old', 'suzuka', 'calsonic_gtr_00', 130000, 'gt4:1', 1)`); err != nil {
		t.Fatal(err)
	}
	if err := database.MigrateSpecIITimes(t.Context(), db); err != nil {
		t.Fatal(err)
	}
	if got := speciiGet(t, mux, "?course=suzuka&tune=stock"); len(got) != 1 || got[0].Player != "Old" {
		t.Fatalf("migrated: %+v", got)
	}
}

func TestSpecIIEveryTracksTop(t *testing.T) {
	mux, _ := speciiServer(t)
	for i, l := range []struct {
		name, course string
		ms           int64
	}{{"A", "tsukuba", 61000}, {"B", "tsukuba", 60000}, {"C", "tsukuba", 62000}, {"D", "suzuka", 130000}} {
		lap := speciiLap{key: "secret", player: strings.Repeat(string(rune('a'+i)), 32), name: l.name, disc: "gt4:20cef37740c50897", course: l.course, car: "calsonic_gtr_00", ms: l.ms}
		if w := lap.post(mux); w.Code != 200 {
			t.Fatalf("%s: %d %s", l.name, w.Code, w.Body)
		}
	}
	// The game's list: each track's fastest only.
	if got := speciiGet(t, mux, ""); len(got) != 2 {
		t.Fatalf("fastest of each: %+v", got)
	}
	// The page's front: each track's top, by track, numbered on its track.
	got := speciiGet(t, mux, "?per_track=20")
	if len(got) != 4 || got[0].Course != "suzuka" || got[0].Rank != 1 {
		t.Fatalf("every track's top: %+v", got)
	}
	for i, want := range []string{"B", "A", "C"} {
		if got[i+1].Player != want || got[i+1].Rank != i+1 || got[i+1].Course != "tsukuba" {
			t.Fatalf("tsukuba's %d: %+v", i+1, got[i+1])
		}
	}
	if got := speciiGet(t, mux, "?per_track=2"); len(got) != 3 {
		t.Fatalf("two of each: %+v", got)
	}
	req := httptest.NewRequest("GET", "/api/v1/specii/times?per_track=21", nil)
	w := httptest.NewRecorder()
	if mux.ServeHTTP(w, req); w.Code != 400 {
		t.Fatalf("per_track 21: %d", w.Code)
	}
}
