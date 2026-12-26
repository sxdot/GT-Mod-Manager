package web

import (
	"database/sql"
	"errors"
	"log"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"gtmodmanager/server/internal/database"
)

const (
	catalogPageSize = 50
	catalogMaxShown = 1000 // one page grows to this many mods, then "Load more" starts a new one
)

// catalogView is what the Discover page shows. It is read from the page's address and every filter is a link to
// another address, so Back, reload, a shared link and a new tab all give the same list.
type catalogView struct {
	database.CatalogFilter
	Before int64 // only versions older than this one
	Shown  int   // how many mods are listed; "Load more" raises it
}

func parseCatalogView(q url.Values) (catalogView, error) {
	v := catalogView{Shown: catalogPageSize}
	v.Game, v.Category, v.Make = q.Get("game"), q.Get("category"), q.Get("make")
	v.Collection, v.Search = q.Get("collection"), strings.TrimSpace(q.Get("q"))
	if len(v.Game) > 16 || len(v.Category) > 32 || len(v.Make) > 32 || len(v.Collection) > 32 || len(v.Search) > 240 {
		return v, errors.New("Invalid catalog filter")
	}
	if raw := q.Get("before"); raw != "" {
		value, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || value < 1 {
			return v, errors.New("Invalid catalog cursor")
		}
		v.Before = value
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
		"collection": v.Collection, "q": v.Search} {
		if value != "" {
			q.Set(name, value)
		}
	}
	if v.Before > 0 {
		q.Set("before", strconv.FormatInt(v.Before, 10))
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
	v.Before, v.Shown = 0, catalogPageSize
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
	v.Category, v.Collection, v.Make = slug, "", ""
	return v.URL()
}

func (v catalogView) CollectionURL(slug string) string {
	v = v.first()
	v.Category, v.Collection, v.Make = "", slug, ""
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

// more is the address of the list with the next mods, given the cursor after the last one shown.
func (v catalogView) more(next int64) string {
	if v.Shown+catalogPageSize <= catalogMaxShown {
		v.Shown += catalogPageSize
	} else {
		v.Before, v.Shown = next, catalogPageSize
	}
	return v.URL()
}

func (v catalogView) Title() string {
	switch v.Game {
	case "gt3r":
		return "GT3-Revisited modifications"
	case "gt4r":
		return "GT4-Revisited/GT4 SpecII Revisited modifications"
	}
	return "Latest modifications"
}

// Narrowed: the visitor is looking for something, so the page makes room for the list.
func (v catalogView) Narrowed() bool {
	return v.CatalogFilter != database.CatalogFilter{} || v.Before > 0
}

type homePage struct {
	View         catalogView
	PageTitle    string
	Filters      string // the chosen game, category and make
	Categories   []database.Category
	CarMakes     []database.Make
	Collections  []database.Collection
	Catalog      []database.CatalogVersion
	CatalogError bool
	MoreURL      string
	ModCounts    map[string]int
	AppVersion   string
	Current      string
}

// loadCatalogPage reads what the filters and the list need. It answers the request itself when it returns false.
func loadCatalogPage(w http.ResponseWriter, r *http.Request, db *sql.DB) (homePage, bool) {
	page := homePage{Current: "discover"}
	var err error
	if page.View, err = parseCatalogView(r.URL.Query()); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return page, false
	}
	if page.Categories, err = database.Categories(r.Context(), db); err != nil {
		http.Error(w, "Unable to load categories", http.StatusInternalServerError)
		return page, false
	}
	if page.CarMakes, err = database.CarMakes(r.Context(), db); err != nil {
		log.Printf("Load makes: %v", err)
	}
	if page.Collections, err = database.Collections(r.Context(), db); err != nil {
		log.Printf("Load collections: %v", err)
	}
	var next int64
	page.Catalog, next, err = database.CatalogPage(r.Context(), db, page.View.CatalogFilter, page.View.Before, page.View.Shown)
	if err != nil {
		log.Printf("Load catalog: %v", err)
		page.CatalogError = true
	}
	if next != 0 {
		page.MoreURL = page.View.more(next)
	}
	page.Filters = page.filters()
	page.PageTitle = page.title()
	return page, true
}

// filters names the chosen make, category and game, or is empty.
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

func raceGameName(game string) string {
	if game == "gt4r-specii" {
		return "GT4 SpecII Revisited"
	}
	return gameName(game)
}

func gameName(game string) string {
	if game == "gt3r" {
		return "GT3-Revisited"
	}
	return "GT4-Revisited"
}
