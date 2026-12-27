package database

import (
	"context"
	"database/sql"
)

type CatalogVersion struct {
	ID            int64  `json:"id"`
	Slug          string `json:"slug"`
	Name          string `json:"name"`
	Game          string `json:"game"`
	Category      string `json:"category"`
	CategoryLabel string `json:"category_label"`
	Description   string `json:"description"`
	Size          int64  `json:"size_bytes"`
	SHA256        string `json:"sha256"`
	PCSX2         bool   `json:"pcsx2"`
	IncludesDumps bool   `json:"includes_dumps"`
	Version       string `json:"version"`
	Make          string `json:"make,omitempty"`
	MakeLabel     string `json:"make_label,omitempty"`
	Collection    string `json:"collection,omitempty"`
	Downloads     int64  `json:"downloads"`
}

// CatalogFilter narrows the public catalog; empty fields match everything.
type CatalogFilter struct {
	Game, Category, Make, Collection, Search string
}

// Catalog returns one page of 50 public mods, newest first, and the cursor of the next page (0 at the end).
func Catalog(ctx context.Context, db *sql.DB, f CatalogFilter, before int64) ([]CatalogVersion, int64, error) {
	return CatalogPage(ctx, db, f, before, 50)
}

// CatalogPage is Catalog with up to limit mods.
func CatalogPage(ctx context.Context, db *sql.DB, f CatalogFilter, before int64, limit int) ([]CatalogVersion, int64, error) {
	rows, err := db.QueryContext(ctx, `
		SELECT v.id, m.slug, m.name, m.game, m.category, COALESCE(c.label,m.category), m.description, v.version, v.size_bytes, v.sha256,
		       x.version_id IS NOT NULL, COALESCE(x.includes_dumps, 0), gtmods_make(m.name), gtmods_collection(m.name),
		       COALESCE((SELECT n.downloads FROM mod_downloads n WHERE n.mod_id = m.id), 0)
		FROM mod_versions v JOIN mods m ON m.id = v.mod_id
 LEFT JOIN mod_categories c ON c.slug=m.category
		LEFT JOIN version_pcsx2 x ON x.version_id = v.id
		WHERE m.status = 'approved' AND NOT EXISTS(SELECT 1 FROM mod_editor_state e WHERE e.mod_id=m.id AND e.hidden=1) AND v.status = 'approved'
		  AND (? = 0 OR v.id < ?)
		  AND NOT EXISTS (
		      SELECT 1 FROM mod_versions newer
		      WHERE newer.mod_id = m.id AND newer.status = 'approved' AND newer.id > v.id
		  )
		  AND (? = '' OR m.game = ?)
		  AND (? = '' OR (m.category = ? AND (? <> '' OR gtmods_collection(m.name) = '')))
		  AND (? = '' OR gtmods_make(m.name) = ?)
		  AND (? = '' OR gtmods_collection(m.name) = ?)
		  AND (? = '' OR instr(lower(m.name || ' ' || m.description), lower(?)) > 0)
		ORDER BY v.id DESC LIMIT ?
	`, before, before, f.Game, f.Game, f.Category, f.Category, f.Collection, f.Make, f.Make, f.Collection, f.Collection, f.Search, f.Search, limit+1)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	mods := make([]CatalogVersion, 0)
	for rows.Next() {
		var v CatalogVersion
		if err := rows.Scan(&v.ID, &v.Slug, &v.Name, &v.Game, &v.Category, &v.CategoryLabel, &v.Description, &v.Version, &v.Size, &v.SHA256, &v.PCSX2, &v.IncludesDumps, &v.Make, &v.Collection, &v.Downloads); err != nil {
			return nil, 0, err
		}
		v.MakeLabel = MakeLabel(v.Make)
		mods = append(mods, v)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, err
	}
	var next int64
	if len(mods) > limit {
		mods = mods[:limit]
		next = mods[len(mods)-1].ID
	}
	return mods, next, nil
}

// PublicModCounts returns how many mods each game shows publicly: approved, not hidden,
// with at least one approved version (the same rule the catalog uses). GT4 Rebadged mods are left out: they are
// rebadges of cars already counted, so they do not add to the home page totals.
func PublicModCounts(ctx context.Context, db *sql.DB) (map[string]int, error) {
	rows, err := db.QueryContext(ctx, `
		SELECT m.game, COUNT(*) FROM mods m
		WHERE m.status = 'approved' AND NOT EXISTS(SELECT 1 FROM mod_editor_state e WHERE e.mod_id=m.id AND e.hidden=1)
		  AND EXISTS(SELECT 1 FROM mod_versions v WHERE v.mod_id=m.id AND v.status='approved')
		  AND gtmods_collection(m.name) != ?
		GROUP BY m.game`, RebadgedCollection)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	counts := map[string]int{}
	for rows.Next() {
		var game string
		var n int
		if err := rows.Scan(&game, &n); err != nil {
			return nil, err
		}
		counts[game] = n
	}
	return counts, rows.Err()
}
