package web

import (
	"database/sql"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	_ "modernc.org/sqlite"

	"gtmodmanager/server/internal/database"
)

func catalogTestSite(t *testing.T, user **database.User, more ...string) func(path string, want int) string {
	t.Helper()
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	db.SetMaxOpenConns(1)
	if _, err := db.Exec(`
		CREATE TABLE mods(id INTEGER PRIMARY KEY,user_id INTEGER DEFAULT 1,slug TEXT,name TEXT,game TEXT,category TEXT,description TEXT DEFAULT '',status TEXT DEFAULT 'approved');
		CREATE TABLE mod_versions(id INTEGER PRIMARY KEY,mod_id INTEGER,version TEXT DEFAULT '1.0',size_bytes INTEGER DEFAULT 1,sha256 TEXT DEFAULT '',status TEXT DEFAULT 'approved');
		CREATE TABLE version_pcsx2(version_id INTEGER PRIMARY KEY,includes_dumps INTEGER);
		CREATE TABLE users(id INTEGER PRIMARY KEY,username TEXT); INSERT INTO users VALUES(1,'boss'),(2,'Ann'),(3,'idle'),(4,'waiting'),(5,'private');` + database.VersionPresentationSchema + database.CMSSchema + database.RacesSchema + `
		INSERT INTO race_events(id,user_id,title,game,description,starts_at) VALUES(7,1,'Sunday <Cup>','gt4r-specii','Laps',1000000000);`); err != nil {
		t.Fatal(err)
	}
	// 120 Nissans for GT4, then one GT3 livery.
	for i := 1; i <= 121; i++ {
		name, game, category := fmt.Sprintf("Nissan Skyline %d", i), "gt4r", "cars"
		if i == 121 {
			name, game, category = "Castrol colours", "gt3r", "liveries"
		}
		if _, err := db.Exec(`INSERT INTO mods(id,slug,name,game,category) VALUES(?,?,?,?,?)`,
			i, fmt.Sprintf("mod-%d", i), name, game, category); err != nil {
			t.Fatal(err)
		}
		if _, err := db.Exec(`INSERT INTO mod_versions(id,mod_id) VALUES(?,?)`, i, i); err != nil {
			t.Fatal(err)
		}
	}
	for _, statement := range more {
		if _, err := db.Exec(statement); err != nil {
			t.Fatal(err)
		}
	}
	mux := http.NewServeMux()
	if err := RegisterRoutes(mux, db, func(*http.Request) *database.User { return *user }); err != nil {
		t.Fatal(err)
	}
	return func(path string, want int) string {
		t.Helper()
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, httptest.NewRequest("GET", path, nil))
		if w.Code != want {
			t.Fatalf("GET %s: got %d want %d: %s", path, w.Code, want, w.Body)
		}
		if want >= 300 && want < 400 {
			return w.Header().Get("Location")
		}
		return w.Body.String()
	}
}

// The address alone must give the whole view: that is what Back, reload and shared links rely on.
func TestCatalogViewComesFromAddress(t *testing.T) {
	var user *database.User
	get := catalogTestSite(t, &user)
	cards := func(body string) int { return strings.Count(body, `<article `) }
	contains := func(body string, wanted ...string) {
		t.Helper()
		for _, text := range wanted {
			if !strings.Contains(body, text) {
				t.Fatalf("page has no %q", text)
			}
		}
	}
	for _, path := range []string{"/mod-manager", "/mod-manager/results"} {
		all := get(path, 200)
		if cards(all) != 50 {
			t.Fatalf("%s lists %d mods", path, cards(all))
		}
		contains(all, "Latest modifications", `href="/mod-manager?show=100"`, `href="/mod-manager?game=gt3r"`,
			`href="/mod-manager?category=cars"`, "<title>GT Mod Manager</title>")

		found := get(path+"?q=skyline+12&game=gt4r&category=cars&make=nissan", 200)
		if cards(found) != 2 { // 12 and 120
			t.Fatalf("%s search lists %d mods", path, cards(found))
		}
		contains(found, "<title>skyline 12 · Nissan · Cars · GT4-Revisited · GT Mod Manager</title>",
			"/mods/gt4r/mod-120", `aria-current="true">Cars</a>`,
			`href="/mod-manager?category=cars&amp;game=gt4r&amp;q=skyline&#43;12"`, // the selected make, cleared
			`href="/mod-manager?category=cars&amp;game=gt3r&amp;make=nissan&amp;q=skyline&#43;12"`)

		more := get(path+"?game=gt4r&show=100", 200)
		if cards(more) != 100 {
			t.Fatalf("%s shows %d mods of 100", path, cards(more))
		}
		contains(more, `href="/mod-manager?game=gt4r&amp;show=150"`)
		if end := get(path+"?show=150", 200); cards(end) != 121 || !strings.Contains(end, `href="" hidden>Load more`) {
			t.Fatalf("%s shows %d mods at the end", path, cards(end))
		}
		if older := get(path+"?before=11", 200); cards(older) != 10 {
			t.Fatalf("%s shows %d mods before version 11", path, cards(older))
		}
		contains(get(path+"?q=nothing-like-this", 200), "No approved mods match these filters.")
		for _, bad := range []string{"?before=x", "?before=0", "?show=x", "?show=-1", "?game=" + strings.Repeat("g", 17), "?q=" + strings.Repeat("q", 241)} {
			get(path+bad, 400)
		}
	}
	page := get("/mod-manager?q=skyline&category=cars", 200)
	contains(page, `name="q" value="skyline"`, `name="category" value="cars"`)
	if hostile := get("/mod-manager?q="+url.QueryEscape(`"><script>alert(1)</script>`), 200); strings.Contains(hostile, "<script>alert(1)") {
		t.Fatal("the search is not escaped")
	}
	if to := get("/mod-manager/?q=skyline", 308); to != "/mod-manager?q=skyline" {
		t.Fatalf("trailing slash leads to %q", to)
	}
}

func TestByUser(t *testing.T) {
	var user *database.User
	get := catalogTestSite(t, &user, `UPDATE mods SET user_id=2 WHERE id IN (3,121);
		UPDATE mods SET user_id=4,status='pending' WHERE id=5; UPDATE mods SET user_id=5 WHERE id=6;
		INSERT INTO mod_editor_state(mod_id,hidden) VALUES(6,1);
		INSERT INTO version_presentation VALUES(3,'','mods/upload-3.jpg',4);`)
	check := func(body string, wanted, unwanted []string) {
		t.Helper()
		for _, text := range wanted {
			if !strings.Contains(body, text) {
				t.Fatalf("page has no %q", text)
			}
		}
		for _, text := range unwanted {
			if strings.Contains(body, text) {
				t.Fatalf("page has %q", text)
			}
		}
	}
	for _, path := range []string{"/mod-manager", "/mod-manager/results"} {
		check(get(path, 200), []string{`href="/mod-manager?by=user">By User</a>`, "Download ZIP"}, []string{`class="mod-row"`})
		list := get(path+"?by=user", 200)
		check(list, []string{`href="/mod-manager?user=Ann">Ann <span class="count">2 Mods</span>`,
			`href="/mod-manager?user=boss">boss <span class="count">117 Mods</span>`, `aria-current="true">By User</a>`},
			[]string{"user=idle", "user=waiting", "user=private", "<article "})
		if strings.Index(list, "user=Ann") > strings.Index(list, "user=boss") {
			t.Fatal("the uploaders are not in alphabetical order")
		}
		check(get(path+"?by=user&game=gt3r", 200), []string{"1 Mod<", "game=gt3r&amp;user=Ann"}, []string{"user=boss"})
		mods := get(path+"?user=ann", 200)
		check(mods, []string{"Nissan Skyline 3</a>", "Castrol colours</a>", "/api/v1/versions/3/thumbnail", "<p>Cars</p>"},
			[]string{"Download ZIP", "Downloads since", "Skyline 4<", "/versions/121/thumbnail"})
		if n := strings.Count(mods, `<article class="mod-row">`); n != 2 {
			t.Fatalf("%d mods by Ann", n)
		}
		check(get(path+"?user=boss", 200), []string{"/mod-manager?show=100&amp;user=boss"}, nil)
		check(get(path+"?q=skyline&user=Ann", 200), []string{"/mods/gt4r/mod-3"}, []string{"/mods/gt4r/mod-4\""})
		check(get(path+"?q=skyline", 200), []string{`class="mod-row"`}, []string{"Download ZIP"})
		check(get(path+"?user=idle", 200), []string{"No approved mods match"}, []string{"<article "})
		get(path+"?user="+strings.Repeat("u", 33), 400)
	}
}

func TestCatalogMoreStartsNewPageAtLimit(t *testing.T) {
	v, err := parseCatalogView(url.Values{"show": {"99999"}, "q": {"a"}})
	if err != nil || v.Shown != catalogMaxShown {
		t.Fatalf("shown %d, %v", v.Shown, err)
	}
	if got := v.more(42); got != "/mod-manager?before=42&q=a" {
		t.Fatalf("next page %q", got)
	}
}

func TestAccountPages(t *testing.T) {
	var user *database.User
	get := catalogTestSite(t, &user)
	if to := get("/mod-manager/submissions?show=50", 303); to != "/mod-manager?dialog=login&next=%2Fmod-manager%2Fsubmissions%3Fshow%3D50" {
		t.Fatalf("signed out: redirected to %q", to)
	}
	get("/admin/moderation", 404)
	user = &database.User{Username: "someone", Role: "contributor"}
	if page := get("/mod-manager/submissions", 200); !strings.Contains(page, `id="submissions-list"`) || !strings.Contains(page, `id="edit-dialog"`) {
		t.Fatal("no submissions page")
	}
	get("/admin/moderation", 404)
	user.Moderator = true
	if page := get("/admin/moderation", 200); !strings.Contains(page, `id="moderation-list"`) || strings.Contains(page, "Back to CMS") {
		t.Fatal("wrong moderation page for a moderator")
	}
	user.Role = "admin"
	if page := get("/admin/moderation", 200); !strings.Contains(page, "Back to CMS") {
		t.Fatal("wrong moderation page for the administrator")
	}
}

func TestRacePage(t *testing.T) {
	var user *database.User
	get := catalogTestSite(t, &user)
	page := get("/races/7", 200) // over long ago, and still there
	for _, text := range []string{"<title>Sunday &lt;Cup&gt; · Race Calendar</title>", `property="og:title" content="Sunday &lt;Cup&gt;"`,
		"GT4 SpecII Revisited race, Sunday, September 9, 2001, 01:46 UTC. Organized by boss.", `data-race="7"`} {
		if !strings.Contains(page, text) {
			t.Fatalf("race page has no %q", text)
		}
	}
	for _, path := range []string{"/races/8", "/races/x"} {
		if page := get(path, 404); !strings.Contains(page, "no longer on the calendar") {
			t.Fatalf("%s has no explanation", path)
		}
	}
}

func TestBannerShrinksWhileLooking(t *testing.T) {
	var user *database.User
	get := catalogTestSite(t, &user)
	if strings.Contains(get("/mod-manager?show=100", 200), "narrowed") {
		t.Fatal("small banner on the plain page")
	}
	if page := get("/mod-manager?q=skyline&game=gt4r", 200); !strings.Contains(page, `<main class="narrowed">`) || !strings.Contains(page, `>: GT4-Revisited</span>`) {
		t.Fatal("no small banner, or the Filters button does not name the game")
	}
}

func TestTouristTrophySection(t *testing.T) {
	var user *database.User
	get := catalogTestSite(t, &user, `INSERT INTO mods(id,slug,name,game,category) VALUES(200,'cbr','Honda CBR','tt-rspec','bikes'),(201,'alps','Alps','tt-rspec','tracks')`,
		`INSERT INTO mod_versions(id,mod_id) VALUES(200,200),(201,201)`)
	check := func(page string, want []string, not ...string) {
		t.Helper()
		for _, s := range want {
			if !strings.Contains(page, s) {
				t.Errorf("missing %q", s)
			}
		}
		for _, s := range not {
			if strings.Contains(page, s) {
				t.Errorf("unexpected %q", s)
			}
		}
	}
	bikes, tracks, other := `href="/mod-manager?category=bikes&amp;game=tt-rspec"`, `href="/mod-manager?category=tracks&amp;game=tt-rspec"`, `href="/mod-manager?category=other&amp;game=tt-rspec"`
	check(get("/mod-manager", 200), []string{bikes, tracks, other, `href="/mod-manager?game=tt-rspec"`, "Honda CBR"},
		`href="/mod-manager?category=bikes"`, `href="/mod-manager?category=other"`)
	check(get("/mod-manager/results?game=tt-rspec", 200), []string{"Tourist Trophy: R-Spec modifications", "Honda CBR", "Alps", bikes},
		"Skyline", ">Cars</a>", ">Liveries</a>")
	// The other games have no bikes: their links leave the category behind. Tracks is shared.
	check(get("/mod-manager/results?game=tt-rspec&category=bikes", 200), []string{"Honda CBR", `href="/mod-manager?game=gt4r"`, `href="/mod-manager"`}, "Alps")
	check(get("/mod-manager/results?game=tt-rspec&category=tracks", 200), []string{"Alps", `href="/mod-manager?category=tracks&amp;game=gt4r"`}, "Honda CBR")
	check(get("/mod-manager/results?game=gt4r&category=cars", 200), []string{`href="/mod-manager?game=tt-rspec"`}, "Honda CBR")
	if gameName("tt-rspec") != "Tourist Trophy: R-Spec" {
		t.Error("the game has no name on its mods' pages")
	}
}
