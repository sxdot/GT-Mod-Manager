package api

import (
	"net/http"
	"strconv"
)

type ownSubmission struct {
	ModID     int64  `json:"mod_id"`
	ID        int64  `json:"id"`
	Name      string `json:"name"`
	Version   string `json:"version"`
	Game      string `json:"game"`
	Category  string `json:"category"`
	Status    string `json:"status"`
	ModStatus string `json:"-"`
	Size      int64  `json:"size_bytes"`
	Reason    string `json:"rejection_reason,omitempty"`
	Download  bool   `json:"download_available"`
	Private   bool   `json:"private"`
}

func (a *AuthAPI) submissions(w http.ResponseWriter, r *http.Request) {
	user := a.requireSession(w, r)
	if user == nil {
		return
	}

	var before int64
	if raw := r.URL.Query().Get("before"); raw != "" {
		value, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || value < 1 {
			fail(w, 400, "Invalid submission cursor")
			return
		}
		before = value
	}

	const pageSize = 25
	rows, err := a.DB.QueryContext(r.Context(), `
		SELECT v.id, m.id, m.name, v.version, m.game, m.category, v.status, m.status, v.size_bytes,
		       CASE WHEN v.status = 'rejected' THEN COALESCE(f.reason, '') ELSE '' END,
		       EXISTS(SELECT 1 FROM mod_editor_state e WHERE e.mod_id = m.id AND e.hidden = 1)
		FROM mod_versions v JOIN mods m ON m.id = v.mod_id
		LEFT JOIN moderation_feedback f ON f.version_id = v.id
		WHERE m.user_id = ? AND (? = 0 OR v.id < ?)
		ORDER BY v.id DESC LIMIT ?
	`, user.ID, before, before, pageSize+1)
	if err != nil {
		fail(w, 500, "Could not load submissions")
		return
	}
	defer rows.Close()

	entries := make([]ownSubmission, 0, pageSize+1)
	for rows.Next() {
		var entry ownSubmission
		if err := rows.Scan(&entry.ID, &entry.ModID, &entry.Name, &entry.Version, &entry.Game,
			&entry.Category, &entry.Status, &entry.ModStatus, &entry.Size, &entry.Reason, &entry.Private); err != nil {
			fail(w, 500, "Could not load submissions")
			return
		}
		entry.Download = entry.Status == "approved" && entry.ModStatus == "approved"
		entries = append(entries, entry)
	}
	if rows.Err() != nil {
		fail(w, 500, "Could not load submissions")
		return
	}

	var next int64
	if len(entries) > pageSize {
		entries = entries[:pageSize]
		next = entries[len(entries)-1].ID
	}
	respond(w, 200, map[string]any{"submissions": entries, "next": next})
}
