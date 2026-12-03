package api

import "net/http"

type catalogVersion struct {
	ID          int64  `json:"id"`
	Name        string `json:"name"`
	Game        string `json:"game"`
	Category    string `json:"category"`
	Description string `json:"description"`
	Version     string `json:"version"`
}

func (a *DownloadAPI) catalog(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query()
	game, category, search := query.Get("game"), query.Get("category"), query.Get("q")
	if len(game) > 16 || len(category) > 32 || len(search) > 240 {
		fail(w, 400, "Invalid catalog filter")
		return
	}
	rows, err := a.DB.QueryContext(r.Context(), `
		SELECT v.id, m.name, m.game, m.category, m.description, v.version
		FROM mod_versions v JOIN mods m ON m.id = v.mod_id
		WHERE m.status = 'approved' AND v.status = 'approved'
		  AND (? = '' OR m.game = ?)
		  AND (? = '' OR m.category = ?)
		  AND (? = '' OR instr(lower(m.name || ' ' || m.description), lower(?)) > 0)
		ORDER BY v.id DESC LIMIT 50
	`, game, game, category, category, search, search)
	if err != nil {
		fail(w, 500, "Could not load mods")
		return
	}
	defer rows.Close()
	mods := make([]catalogVersion, 0)
	for rows.Next() {
		var v catalogVersion
		if err := rows.Scan(&v.ID, &v.Name, &v.Game, &v.Category, &v.Description, &v.Version); err != nil {
			fail(w, 500, "Could not load mods")
			return
		}
		mods = append(mods, v)
	}
	if rows.Err() != nil {
		fail(w, 500, "Could not load mods")
		return
	}
	respond(w, 200, mods)
}
