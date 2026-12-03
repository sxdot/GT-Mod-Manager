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
	game, category, search := query.Get("game"), query.Get("category"), query.Get("q")
	if len(game) > 16 || len(category) > 32 || len(search) > 240 {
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
	mods, next, err := database.Catalog(r.Context(), a.DB, game, category, search, before)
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
