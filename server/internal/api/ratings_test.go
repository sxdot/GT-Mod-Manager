package api

import (
	"context"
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

func TestRatings(t *testing.T) {
	db, err := database.Open(filepath.Join(t.TempDir(), "site.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	if _, err := db.Exec(testSchema + database.VersionPresentationSchema + database.PCSX2Schema + database.ModFoldersSchema + `
		ALTER TABLE mod_versions ADD COLUMN created_at DATETIME;
		INSERT INTO users(id,username,email,password_hash,role) VALUES(1,'maker','a','x','contributor'),(2,'fan','b','x','contributor');
		INSERT INTO mods(id,user_id,name,slug,game,category,status) VALUES
			(1,1,'Once','once','gt4r','cars','approved'),(2,1,'Often','often','gt4r','cars','approved'),
			(3,1,'Never','never','gt4r','cars','approved'),(4,1,'Private','private','gt4r','cars','approved'),
			(5,1,'Bad','bad','gt4r','cars','approved');
		INSERT INTO mod_versions(id,mod_id,version,filename,storage_path,size_bytes,sha256,status) VALUES
			(1,1,'1.0','a','mods/1',4,'aa','approved'),(2,2,'1.0','a','mods/2',4,'bb','approved'),
			(3,3,'1.0','a','mods/3',4,'cc','approved'),(4,4,'1.0','a','mods/4',4,'dd','approved'),(5,5,'1.0','a','mods/5',4,'ee','approved');
		INSERT INTO mod_editor_state(mod_id,hidden) VALUES(4,1)`); err != nil {
		t.Fatal(err)
	}
	session := func(user int64) string {
		token, hash, err := auth.GenerateSessionToken()
		if err == nil {
			err = database.CreateSession(context.Background(), db, user, hash, time.Now().Add(time.Hour))
		}
		if err != nil {
			t.Fatal(err)
		}
		return token
	}
	maker, fan := session(1), session(2)
	a := &AuthAPI{DB: db, PublicURL: "https://gtmods.example.com"}
	ratings := &RatingAPI{Auth: a}
	now := time.Now()
	ratings.limit.now = func() time.Time { return now }
	mux := http.NewServeMux()
	ratings.RegisterRoutes(mux)
	(&DownloadAPI{Auth: a, DB: db}).RegisterRoutes(mux)
	address := "192.0.2.1:1000"
	headers := map[string]string{}
	send := func(method, path, token, body string, want int) ratingAnswer {
		t.Helper()
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		r.RemoteAddr = address
		if token != "" {
			r.AddCookie(&http.Cookie{Name: cookieName, Value: token})
		}
		if body != "" {
			r.Header.Set("Content-Type", "application/json")
		}
		for name, value := range headers {
			r.Header.Set(name, value)
		}
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("%s %s %s: got %d want %d: %s", method, path, body, w.Code, want, w.Body)
		}
		var answer ratingAnswer
		if want == 200 {
			if err := json.Unmarshal(w.Body.Bytes(), &answer); err != nil {
				t.Fatal(err)
			}
		}
		return answer
	}
	url := func(slug string) string { return "/api/v1/mods/gt4r/" + slug + "/rating" }
	game := func(slug string, player, stars, want int) ratingAnswer {
		t.Helper()
		return send("POST", url(slug), "", fmt.Sprintf(`{"stars":%d,"voter":"%064x"}`, stars, player), want)
	}

	// An account: one vote, changed and taken back.
	if got := send("GET", url("once"), "", "", 200); got.Votes != 0 || got.Stars != 0 || got.Yours != 0 {
		t.Errorf("unrated: %+v", got)
	}
	send("POST", url("once"), "", `{"stars":5}`, 401)
	send("POST", url("once"), fan, `{"stars":3}`, 200)
	if got := send("POST", url("once"), fan, `{"stars":5}`, 200); got.Votes != 1 || got.Stars != 5 || got.Yours != 5 {
		t.Errorf("changed: %+v", got)
	}
	if got := send("GET", url("once"), fan, "", 200); got.Yours != 5 || got.Own {
		t.Errorf("read back: %+v", got)
	}
	if got := send("POST", url("once"), fan, `{"stars":0}`, 200); got.Votes != 0 || got.Yours != 0 {
		t.Errorf("taken back: %+v", got)
	}
	send("POST", url("once"), fan, `{"stars":5}`, 200)
	send("POST", url("once"), maker, `{"stars":5}`, 403)
	if got := send("GET", url("once"), maker, "", 200); !got.Own || got.Yours != 0 {
		t.Errorf("own: %+v", got)
	}
	// What is no vote.
	for _, body := range []string{`{"stars":6}`, `{"stars":-1}`, `{"stars":4.5}`, `{}`, `{"stars":5,"voter":"me"}`, `{"stars":5,"x":1}`, `[]`} {
		send("POST", url("once"), fan, body, 400)
	}
	send("POST", url("private"), fan, `{"stars":5}`, 404)
	send("POST", url("nothing"), fan, `{"stars":5}`, 404)
	headers["Origin"] = "https://evil.example"
	send("POST", url("once"), fan, `{"stars":1}`, 403)
	headers["Origin"] = a.PublicURL
	send("POST", url("once"), fan, `{"stars":5}`, 200)
	game("once", 1, 5, 400) // (a browser has an account)
	delete(headers, "Origin")
	headers["Content-Type"] = "text/plain"
	send("POST", url("once"), fan, `{"stars":1}`, 415)
	delete(headers, "Content-Type")

	// The game: 4, 4, 5, 5, 5 and 4 from three households are 4.5 stars.
	for i, stars := range []int{4, 4, 5, 5, 5, 4} {
		address = fmt.Sprintf("198.51.100.%d:1000", i/3)
		game("often", i+1, stars, 200)
	}
	if got := game("often", 6, 4, 200); got.Votes != 6 || got.Stars != 4.5 || got.Yours != 4 {
		t.Errorf("often: %+v", got)
	}
	// A fourth key of an address is refused, one it had is not, and another address may go on.
	game("often", 7, 1, 429)
	if got := game("often", 5, 4, 200); got.Votes != 6 || got.Yours != 4 {
		t.Errorf("a changed vote: %+v", got)
	}
	// Taking votes back does not make room for more.
	game("often", 5, 0, 200)
	game("often", 8, 1, 429)
	game("often", 5, 5, 200)
	address = "198.51.100.77:1000"
	game("bad", 1, 1, 200)
	for i := 0; i < votesPerHour-1; i++ {
		game("bad", 1, 1+i%2, 200)
	}
	game("bad", 1, 1, 429)
	now = now.Add(time.Hour)
	game("bad", 1, 1, 200)
	var stored string
	if err := db.QueryRow(`SELECT group_concat(voter) FROM mod_ratings`).Scan(&stored); err != nil || strings.Contains(stored, "000000000000000000") || strings.Contains(stored, "198.51") {
		t.Errorf("keys or addresses are stored: %s %v", stored, err)
	}

	// The store: one 5 comes below many good votes, mods without votes come last, and nothing is said of stars there.
	list := func(path string) ([]database.StoreMod, string) {
		t.Helper()
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, httptest.NewRequest("GET", path, nil))
		var answer struct {
			Mods []database.StoreMod `json:"mods"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &answer); w.Code != 200 || err != nil {
			t.Fatalf("%s: %d %v", path, w.Code, err)
		}
		order := ""
		for _, m := range answer.Mods {
			order += m.Slug + " "
		}
		return answer.Mods, order
	}
	mods, order := list("/api/v1/store/gt4r?sort=rated")
	if order != "often once bad never " {
		t.Errorf("rated: %s", order)
	}
	for i := 1; i < len(mods); i++ {
		if mods[i].Score >= mods[i-1].Score {
			t.Errorf("the scores do not fall: %+v", mods)
		}
	}
	if mods[0].Votes != 6 || mods[0].Stars != 4.5 || mods[3].Votes != 0 || mods[3].Stars != 0 {
		t.Errorf("rated: %+v", mods)
	}
	if _, order := list("/api/v1/store/gt4r"); order != "bad never often once " {
		t.Errorf("newest: %s", order)
	}
	send("GET", "/api/v1/store/gt4r?sort=best", "", "", 400)

	// A new version keeps the votes; a deleted mod takes them along.
	if _, err := db.Exec(`INSERT INTO mod_versions(id,mod_id,version,filename,storage_path,size_bytes,sha256,status) VALUES(9,2,'2.0','a','mods/9',4,'ff','approved')`); err != nil {
		t.Fatal(err)
	}
	if mods, _ := list("/api/v1/store/gt4r"); mods[0].ID != 9 || mods[0].Votes != 6 {
		t.Errorf("after an update: %+v", mods[0])
	}
	if mod, err := database.FindPublicMod(context.Background(), db, "gt4r", "often"); err != nil || mod.Votes != 6 || mod.Stars != 4.5 {
		t.Errorf("the mod's page: %+v %v", mod, err)
	}
	if _, err := db.Exec(`DELETE FROM mod_versions WHERE mod_id=2; DELETE FROM mods WHERE id=2`); err != nil {
		t.Fatal(err)
	}
	var left int
	if db.QueryRow(`SELECT COUNT(*) FROM mod_ratings WHERE mod_id=2`).Scan(&left); left != 0 {
		t.Errorf("%d votes of a deleted mod are left", left)
	}
}

func TestVotersOfAnAddressAreForgotten(t *testing.T) {
	now := time.Now()
	l := voteLimiter{now: func() time.Time { return now }}
	for i := 0; i < votersPerAddress; i++ {
		if why := l.allow("a", 1, fmt.Sprint(i), false); why != "" {
			t.Fatal(why)
		}
	}
	if l.allow("a", 1, "more", false) == "" || l.allow("a", 2, "more", false) != "" || l.allow("b", 1, "more", false) != "" {
		t.Error("the limit is for an address and a mod")
	}
	now = now.Add(voterMemory + time.Hour)
	if why := l.allow("a", 1, "more", false); why != "" {
		t.Error(why)
	}
}
