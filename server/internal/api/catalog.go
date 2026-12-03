package api

import (
	"net/http"

	"gtmodmanager/server/internal/database"
)

func (a *DownloadAPI) catalog(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query()
	game, category, search := query.Get("game"), query.Get("category"), query.Get("q")
	if len(game) > 16 || len(category) > 32 || len(search) > 240 {
		fail(w, 400, "Invalid catalog filter")
		return
	}
	mods, err := database.Catalog(r.Context(), a.DB, game, category, search)
	if err != nil {
		fail(w, 500, "Could not load mods")
		return
	}
	respond(w, 200, mods)
}
