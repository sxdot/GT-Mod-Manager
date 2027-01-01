package web

import (
	"database/sql"
	"errors"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"gtmodmanager/server/internal/database"
)

const (
	catalogPageSize = 50
	catalogMaxShown = 1000 // one page grows to this many mods, then "Load more" starts a new one
)

// catalogSort is a choice of the "Sort by" list; the first is what an address without one gives.
type catalogSort struct{ Value, Label string }

var catalogSorts = []catalogSort{
	{"", "Newest"},
	{database.SortRated, "Highest rated"},
	{database.SortPopular, "Most popular"},
	{database.SortName, "Name (A–Z)"},
	{database.SortOldest, "Oldest"},
}

// catalogView is what the Discover page shows. It is read from the page's address and every filter is a link to
// another address, so Back, reload, a shared link and a new tab all give the same list.
type catalogView struct {
	database.CatalogFilter
	Users bool   // the list of uploaders instead of mods
	Sort  string // one of catalogSorts
	Skip  int    // how many mods of the list come before this page
	Shown int    // how many mods are listed; "Load more" raises it
}

func parseCatalogView(q url.Values) (catalogView, error) {
	v := catalogView{Shown: catalogPageSize}
	v.Game, v.Category, v.Make = q.Get("game"), q.Get("category"), q.Get("make")
	v.Collection, v.Search = q.Get("collection"), strings.TrimSpace(q.Get("q"))
	v.User = q.Get("user")
	if len(v.Game) > 16 || len(v.Category) > 32 || len(v.Make) > 32 || len(v.Collection) > 32 || len(v.Search) > 240 || len(v.User) > 32 {
		return v, errors.New("Invalid catalog filter")
	}
	// By User is one of the categories, so it does not combine with the others. A search looks for mods.
	v.Users = q.Get("by") == "user" && v.User == "" && v.Search == ""
	if v.Users || v.User != "" {
		v.Category, v.Collection, v.Make = "", "", ""
	}
	v.Sort = q.Get("sort")
	if !slices.ContainsFunc(catalogSorts, func(s catalogSort) bool { return s.Value == v.Sort }) {
		return v, errors.New("Invalid catalog order")
	}
	if raw := q.Get("skip"); raw != "" {
		value, err := strconv.Atoi(raw)
		if err != nil || value < 1 {
			return v, errors.New("Invalid catalog page")
		}
		v.Skip = value
	}
	if raw := q.Get("show"); raw != "" {
		value, err := strconv.Atoi(raw)
		if err != nil || value < 1 {
			return v, errors.New("Invalid catalog size")
		}
		v.Shown = min(max(value, catalogPageSize), catalogMaxShown)
	}
	return v, nil
}

func (v catalogView) URL() string {
	q := url.Values{}
	for name, value := range map[string]string{"game": v.Game, "category": v.Category, "make": v.Make,
		"collection": v.Collection, "q": v.Search, "user": v.User, "sort": v.Sort} {
		if value != "" {
			q.Set(name, value)
		}
	}
	if v.Users {
		q.Set("by", "user")
	}
	if v.Skip > 0 {
		q.Set("skip", strconv.Itoa(v.Skip))
	}
	if v.Shown > catalogPageSize {
		q.Set("show", strconv.Itoa(v.Shown))
	}
	if len(q) == 0 {
		return "/mod-manager"
	}
	return "/mod-manager?" + q.Encode()
}

// first is the same view from its first page, where a changed filter starts.
func (v catalogView) first() catalogView {
	v.Skip, v.Shown = 0, catalogPageSize
	return v
}

func (v catalogView) GameURL(game string) string {
	v = v.first()
	v.Game = game
	return v.URL()
}

// One category or collection at a time; each opens its own makes.
func (v catalogView) CategoryURL(slug string) string {
	v = v.first()
	v.Category, v.Collection, v.Make, v.User, v.Users = slug, "", "", "", false
	return v.URL()
}

func (v catalogView) CollectionURL(slug string) string {
	v = v.first()
	v.Category, v.Collection, v.Make, v.User, v.Users = "", slug, "", "", false
	return v.URL()
}

// UsersURL is the list of uploaders.
func (v catalogView) UsersURL() string {
	v = v.first()
	v.Category, v.Collection, v.Make, v.User, v.Search, v.Users = "", "", "", "", "", true
	return v.URL()
}

func (v catalogView) UserURL(username string) string {
	v = v.first()
	v.User, v.Users = username, false
	return v.URL()
}

// MakeURL selects a make, or clears it when it is the one shown.
func (v catalogView) MakeURL(slug string) string {
	v = v.first()
	if v.Make == slug {
		slug = ""
	}
	v.Make = slug
	return v.URL()
}

// more is the address of the list with the next mods.
func (v catalogView) more() string {
	if v.Shown+catalogPageSize <= catalogMaxShown {
		v.Shown += catalogPageSize
	} else {
		v.Skip, v.Shown = v.Skip+v.Shown, catalogPageSize
	}
	return v.URL()
}

func (v catalogView) Title() string {
	if v.Users {
		return "Mods by user"
	}
	if v.User != "" {
		return "Mods by " + v.User
	}
	switch v.Game {
	case "gt3r":
		return "GT3 Race Edition modifications"
	case "gt4r":
		return "GT4 R-Spec modifications"
	}
	switch v.Sort {
	case database.SortRated:
		return "Highest rated modifications"
	case database.SortPopular:
		return "Most popular modifications"
	case database.SortName, database.SortOldest:
		return "All modifications"
	}
	return "Latest modifications"
}

// Compact: one uploader's mods and search results are short rows, with the details left to each mod's page.
func (v catalogView) Compact() bool { return v.User != "" || v.Search != "" }

// Narrowed: the visitor is looking for something, so the page makes room for the list.
func (v catalogView) Narrowed() bool {
	return v.CatalogFilter != database.CatalogFilter{} || v.Users || v.Skip > 0
}

type homePage struct {
	View         catalogView
	PageTitle    string
	Filters      string // the chosen game, category and make
	Categories   []database.Category
	CarMakes     []database.Make
	Collections  []database.Collection
	Catalog      []database.CatalogVersion
	Uploaders    []database.Uploader
	CatalogError bool
	Sorts        []catalogSort
	Count        string // "Showing 50 of 412 mods"
	MoreURL      string
	ModCounts    map[string]int
	AppVersion   string
	Current      string
}

// loadCatalogPage reads what the filters and the list need. It answers the request itself when it returns false.
func loadCatalogPage(w http.ResponseWriter, r *http.Request, db *sql.DB) (homePage, bool) {
	page := homePage{Current: "discover", Sorts: catalogSorts}
	var err error
	if page.View, err = parseCatalogView(r.URL.Query()); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return page, false
	}
	if page.Categories, err = database.Categories(r.Context(), db); err != nil {
		http.Error(w, "Unable to load categories", http.StatusInternalServerError)
		return page, false
	}
	if page.CarMakes, err = database.CarMakes(r.Context(), db, page.View.CatalogFilter); err != nil {
		log.Printf("Load makes: %v", err)
	}
	if page.Collections, err = database.Collections(r.Context(), db, page.View.CatalogFilter); err != nil {
		log.Printf("Load collections: %v", err)
	}
	total := 0
	if page.View.Users {
		page.Uploaders, err = database.Uploaders(r.Context(), db, page.View.Game)
	} else {
		page.Catalog, total, err = database.SortedCatalog(r.Context(), db, page.View.CatalogFilter, page.View.Sort, page.View.Skip, page.View.Shown)
	}
	if err != nil {
		log.Printf("Load catalog: %v", err)
		page.CatalogError = true
	}
	last := page.View.Skip + len(page.Catalog)
	if last < total && len(page.Catalog) > 0 {
		page.MoreURL = page.View.more()
	}
	page.Count = catalogCount(page.View.Skip, last, total)
	page.Filters = page.filters()
	page.PageTitle = page.title()
	return page, true
}

// catalogCount tells how much of the list is on the page, or is empty for an empty list.
func catalogCount(skipped, last, total int) string {
	switch {
	case last <= skipped:
		return ""
	case skipped > 0:
		return fmt.Sprintf("Showing %d–%d of %d mods", skipped+1, last, total)
	case last < total:
		return fmt.Sprintf("Showing %d of %d mods", last, total)
	case total == 1:
		return "1 mod"
	}
	return fmt.Sprintf("%d mods", total)
}

// filters names the chosen make, category, uploader and game, or is empty.
func (p homePage) filters() string {
	var parts []string
	if label := database.MakeLabel(p.View.Make); label != "" {
		parts = append(parts, label)
	}
	for _, c := range p.Categories {
		if c.Slug == p.View.Category {
			parts = append(parts, c.Label)
		}
	}
	for _, c := range p.Collections {
		if c.Slug == p.View.Collection {
			parts = append(parts, c.Label)
		}
	}
	if p.View.Users {
		parts = append(parts, "By User")
	}
	if p.View.User != "" {
		parts = append(parts, "By "+p.View.User)
	}
	if p.View.Game == "gt3r" || p.View.Game == "gt4r" {
		parts = append(parts, gameName(p.View.Game))
	}
	return strings.Join(parts, " · ")
}

// title names the view in the browser's tab and history.
func (p homePage) title() string {
	title := "GT Mod Manager"
	if p.Filters != "" {
		title = p.Filters + " · " + title
	}
	if p.View.Search != "" {
		title = p.View.Search + " · " + title
	}
	return title
}

// raceGameName names the game a race is held in. Unlike the catalog's two sections, GT4 R-Spec and GT4 Revisited are
// separate games here.
func raceGameName(game string) string { return database.RaceGameName(game) }

// gameName names a section of the catalog.
func gameName(game string) string {
	if game == "gt3r" {
		return "GT3 Race Edition"
	}
	return "GT4 R-Spec"
}
