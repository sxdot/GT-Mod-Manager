package database

import (
	"context"
	"database/sql"
)

type CatalogVersion struct {
	ID          int64  `json:"id"`
	Name        string `json:"name"`
	Game        string `json:"game"`
	Category    string `json:"category"`
	Description string `json:"description"`
	Version     string `json:"version"`
}

func Catalog(ctx context.Context, db *sql.DB, game, category, search string) ([]CatalogVersion, error) {
	rows, err := db.QueryContext(ctx, `
		SELECT v.id, m.name, m.game, m.category, m.description, v.version
		FROM mod_versions v JOIN mods m ON m.id = v.mod_id
		WHERE m.status = 'approved' AND v.status = 'approved'
		  AND (? = '' OR m.game = ?)
		  AND (? = '' OR m.category = ?)
		  AND (? = '' OR instr(lower(m.name || ' ' || m.description), lower(?)) > 0)
		ORDER BY v.id DESC LIMIT 50
	`, game, game, category, category, search, search)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	mods := make([]CatalogVersion, 0)
	for rows.Next() {
		var v CatalogVersion
		if err := rows.Scan(&v.ID, &v.Name, &v.Game, &v.Category, &v.Description, &v.Version); err != nil {
			return nil, err
		}
		mods = append(mods, v)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return mods, nil
}
