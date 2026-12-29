package database

import (
	"context"
	"database/sql"
)

// StoreMod is a mod as a game's own store lists it: its newest public version, without the description (the game asks
// for one mod's when the player looks at it).
type StoreMod struct {
	ModID         int64  `json:"mod_id"`
	ID            int64  `json:"id"` // the version's
	Slug          string `json:"slug"`
	Name          string `json:"name"`
	Game          string `json:"game"`
	Category      string `json:"category"`
	CategoryLabel string `json:"category_label"`
	Collection    string `json:"collection,omitempty"`
	Make          string `json:"make,omitempty"`
	MakeLabel     string `json:"make_label,omitempty"`
	Author        string `json:"author"`
	Version       string `json:"version"`
	Size          int64  `json:"size_bytes"`
	SHA256        string `json:"sha256"`
	PCSX2         bool   `json:"pcsx2"`
	IncludesDumps bool   `json:"includes_dumps"`
	Downloads     int64  `json:"downloads"`
	Pictures      int    `json:"pictures"`
	Updated       string `json:"updated"` // when the version was uploaded, UTC
}

// StoreMods returns every public mod of a game, newest first.
func StoreMods(ctx context.Context, db *sql.DB, game string) ([]StoreMod, error) {
	rows, err := db.QueryContext(ctx, `
		SELECT m.id, v.id, m.slug, m.name, m.game, m.category, COALESCE(c.label, m.category),
		       gtmods_collection(m.name), gtmods_make(m.name), u.username, v.version, v.size_bytes, v.sha256,
		       x.version_id IS NOT NULL, COALESCE(x.includes_dumps, 0),
		       COALESCE((SELECT n.downloads FROM mod_downloads n WHERE n.mod_id = m.id), 0),
		       (SELECT COUNT(*) FROM version_pictures p WHERE p.version_id = v.id),
		       COALESCE(strftime('%Y-%m-%dT%H:%M:%SZ', v.created_at), '')
		FROM mods m
		JOIN users u ON u.id = m.user_id
		JOIN mod_versions v ON v.id = (SELECT MAX(n.id) FROM mod_versions n WHERE n.mod_id = m.id AND n.status = 'approved')
		LEFT JOIN mod_categories c ON c.slug = m.category
		LEFT JOIN version_pcsx2 x ON x.version_id = v.id
		WHERE m.game = ? AND m.status = 'approved'
		  AND NOT EXISTS(SELECT 1 FROM mod_editor_state e WHERE e.mod_id = m.id AND e.hidden = 1)
		ORDER BY v.id DESC`, game)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	mods := []StoreMod{}
	for rows.Next() {
		var m StoreMod
		if err := rows.Scan(&m.ModID, &m.ID, &m.Slug, &m.Name, &m.Game, &m.Category, &m.CategoryLabel, &m.Collection, &m.Make,
			&m.Author, &m.Version, &m.Size, &m.SHA256, &m.PCSX2, &m.IncludesDumps, &m.Downloads, &m.Pictures, &m.Updated); err != nil {
			return nil, err
		}
		m.MakeLabel = MakeLabel(m.Make)
		mods = append(mods, m)
	}
	return mods, rows.Err()
}
