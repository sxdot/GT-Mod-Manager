package api

import (
	"database/sql"
	"errors"
	"net/http"
	"strconv"

	"gtmodmanager/server/internal/database"
)

func (a *DownloadAPI) catalog(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query()
	filter := database.CatalogFilter{Game: query.Get("game"), Category: query.Get("category"),
		Make: query.Get("make"), Collection: query.Get("collection"), Search: query.Get("q")}
	if len(filter.Game) > 16 || len(filter.Category) > 32 || len(filter.Make) > 32 || len(filter.Collection) > 32 || len(filter.Search) > 240 {
		fail(w, 400, "Invalid catalog filter")
		return
	}
	var before int64
	if raw := query.Get("before"); raw != "" {
		value, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || value < 1 {
			fail(w, 400, "Invalid catalog cursor")
			return
		}
		before = value
	}
	mods, next, err := database.Catalog(r.Context(), a.DB, filter, before)
	if err != nil {
		fail(w, 500, "Could not load mods")
		return
	}
	if next != 0 {
		w.Header().Set("X-GTMods-Next-Cursor", strconv.FormatInt(next, 10))
	}
	respond(w, 200, mods)
}

func (a *DownloadAPI) modDetails(w http.ResponseWriter, r *http.Request) {
	mod, err := database.FindPublicMod(r.Context(), a.DB, r.PathValue("game"), r.PathValue("slug"))
	if errors.Is(err, sql.ErrNoRows) {
		fail(w, 404, "Mod not found")
		return
	}
	if err != nil {
		fail(w, 500, "Could not load mod")
		return
	}
	respond(w, 200, mod)
}

// latestVersions lists every public mod's newest version. The app compares its installed mods with it itself, so the
// site is not told which ones a player has.
func (a *DownloadAPI) latestVersions(w http.ResponseWriter, r *http.Request) {
	versions, err := database.LatestVersions(r.Context(), a.DB)
	if err != nil {
		fail(w, 500, "Could not load mod versions")
		return
	}
	w.Header().Set("Cache-Control", "no-cache")
	respond(w, 200, versions)
}
