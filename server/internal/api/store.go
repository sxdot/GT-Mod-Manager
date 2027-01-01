package api

import (
	"net/http"

	"gtmodmanager/server/internal/database"
)

// store answers a game's own mod store: every public mod of that game at once, so the game can sort, search and look for
// updates itself, and the site is not told which mods a player has.
func (a *DownloadAPI) store(w http.ResponseWriter, r *http.Request) {
	game := r.PathValue("game")
	if len(game) > 16 {
		fail(w, 404, "Unknown game")
		return
	}
	sort := r.URL.Query().Get("sort")
	if !database.KnownSort(sort) {
		fail(w, 400, "Invalid catalog order")
		return
	}
	mods, err := database.StoreMods(r.Context(), a.DB, game, sort)
	if err != nil {
		fail(w, 500, "Could not load mods")
		return
	}
	respond(w, 200, map[string]any{"mods": mods})
}
