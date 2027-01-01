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
		contains(found, "<title>skyline 12 · Nissan · Cars · GT4 R-Spec · GT Mod Manager</title>",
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
		contains(all, "Showing 50 of 121 mods")
		rest := get(path+"?skip=111", 200)
		if cards(rest) != 10 {
			t.Fatalf("%s shows %d mods after the first 111", path, cards(rest))
		}
		contains(rest, "Showing 112–121 of 121 mods", `href="" hidden>Load more`)
		contains(get(path+"?q=nothing-like-this", 200), "No approved mods match these filters.")
		for _, bad := range []string{"?skip=x", "?skip=0", "?sort=x", "?show=x", "?show=-1", "?game=" + strings.Repeat("g", 17), "?q=" + strings.Repeat("q", 241)} {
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

func TestCatalogSort(t *testing.T) {
	var user *database.User
	get := catalogTestSite(t, &user, `INSERT INTO mod_downloads(mod_id,downloads) VALUES(7,5),(90,30),(121,12)`,
		`INSERT INTO mod_ratings(mod_id,voter,stars) VALUES(40,'user:1',4),(40,'user:2',5),(40,'user:3',4),(40,'user:4',5),(30,'user:1',5)`)
	for sort, want := range map[string][]string{
		"":              {"121", "120", "119"},
		"?sort=popular": {"90", "121", "7", "120"},  // equal downloads: newest first
		"?sort=rated":   {"40", "30", "121", "120"}, // four 4.5s before one 5, then those without votes
		"?sort=name":    {"121", "1", "10", "100"},
		"?sort=oldest":  {"1", "2", "3"},
	} {
		page, last := get("/mod-manager"+sort, 200), -1
		for _, id := range want {
			at := strings.Index(page, "/mod-"+id+`"`)
			if at <= last {
				t.Fatalf("%q: mod %s is not in its place", sort, id)
			}
			last = at
		}
	}
	rated := get("/mod-manager?sort=rated", 200)
	for _, text := range []string{`aria-label="4.5 out of 5 stars"><span style="width: 90%">`, "4.5 &middot; 4 votes", "5 &middot; 1 vote<", "Not rated yet", "Highest rated modifications"} {
		if !strings.Contains(rated, text) {
			t.Fatalf("page has no %q", text)
		}
	}
	page := get("/mod-manager?category=cars&sort=popular", 200) // filters and Load more keep the order
	for _, text := range []string{`<option value="popular" selected>`, `href="/mod-manager?category=cars&amp;show=100&amp;sort=popular"`,
		`href="/mod-manager?category=cars&amp;game=gt3r&amp;sort=popular"`, "Showing 50 of 120 mods"} {
		if !strings.Contains(page, text) {
			t.Fatalf("page has no %q", text)
		}
	}
}

// The sidebar's count beside a make is the number of mods its link lists.
func TestMakeCountsMatchTheList(t *testing.T) {
	var user *database.User
	get := catalogTestSite(t, &user, `INSERT INTO mods(id,slug,name,game,category) VALUES
			(201,'a','Audi TT','gt3r','cars'),(202,'b','Audi TT','gt4r','cars'),(203,'c','Audi R8','gt4r','cars'),
			(204,'d','Audi S4 (GT4 Rebadged)','gt4r','cars')`,
		`INSERT INTO mod_versions(id,mod_id) SELECT id,id FROM mods WHERE id > 200`)
	for query, want := range map[string]int{
		"category=cars": 3, "category=cars&game=gt4r": 2, "category=cars&game=gt3r": 1, "category=cars&game=gt4r&q=tt": 1,
		"category=cars&q=nothing-like-this": 0, "collection=gt4-rebadged&game=gt4r": 1, "collection=gt4-rebadged&game=gt3r": 0,
	} {
		page := get("/mod-manager/results?make=audi&"+query, 200)
		if !strings.Contains(page, fmt.Sprintf(`>Audi <span class="count">%d</span>`, want)) {
			t.Errorf("%s: the sidebar does not say %d", query, want)
		}
		if n := strings.Count(page, "<article "); n != want {
			t.Errorf("%s: %d mods listed, not %d", query, n, want)
		}
	}
	if strings.Contains(get("/mod-manager/results?category=cars&game=gt3r", 200), ">Nissan <") {
		t.Error("a make without mods for the game is in the sidebar")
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
	if got := v.more(); got != "/mod-manager?q=a&skip=1000" {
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
		"GT4 R-Spec race, Sunday, September 9, 2001, 01:46 UTC. Organized by boss.", `data-race="7"`} {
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
	if page := get("/mod-manager?q=skyline&game=gt4r", 200); !strings.Contains(page, `<main class="narrowed">`) || !strings.Contains(page, `>: GT4 R-Spec</span>`) {
		t.Fatal("no small banner, or the Filters button does not name the game")
	}
}
