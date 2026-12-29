package database

import (
	"context"
	"database/sql"
)

const CMSSchema = modDownloadsSchema + `
CREATE TABLE IF NOT EXISTS mod_categories (
 slug TEXT PRIMARY KEY, label TEXT NOT NULL, sort_order INTEGER NOT NULL DEFAULT 0,
 active INTEGER NOT NULL DEFAULT 1 CHECK(active IN (0,1)), revision INTEGER NOT NULL DEFAULT 0
);
INSERT OR IGNORE INTO mod_categories(slug,label,sort_order) VALUES
 ('textures','Textures',10),('liveries','Liveries',20),('cars','Cars',30),
 ('tracks','Tracks',40),('audio','Audio',50),('gameplay','Gameplay',60),('utilities','Utilities',70),
 ('bikes','Bikes',200),('other','Other',210);
INSERT OR IGNORE INTO mod_categories(slug,label,sort_order) SELECT DISTINCT category,category,100 FROM mods;
CREATE TABLE IF NOT EXISTS mod_editor_state (
 mod_id INTEGER PRIMARY KEY REFERENCES mods(id), revision INTEGER NOT NULL DEFAULT 0,
 hidden INTEGER NOT NULL DEFAULT 0 CHECK(hidden IN (0,1))
);
CREATE TABLE IF NOT EXISTS catalog_audit (
 id INTEGER PRIMARY KEY AUTOINCREMENT, admin_id INTEGER NOT NULL REFERENCES users(id),
 entity TEXT NOT NULL, entity_key TEXT NOT NULL, before_json TEXT NOT NULL,
 after_json TEXT NOT NULL, changed_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
);
CREATE INDEX IF NOT EXISTS idx_catalog_audit_entity ON catalog_audit(entity,entity_key,id);
`

// In reports whether the category is the game's.
func (c Category) In(game string) bool { return CategoryInGame(c.Slug, game) }

type Category struct {
	Slug      string `json:"slug"`
	Label     string `json:"label"`
	SortOrder int    `json:"sort_order"`
	Active    bool   `json:"active"`
	Revision  int64  `json:"revision"`
	ModCount  int64  `json:"mod_count"`
	// The games it is for, set by Categories.
	Games []string `json:"games,omitempty"`
}

func Categories(ctx context.Context, db *sql.DB) ([]Category, error) {
	rows, err := db.QueryContext(ctx, `SELECT c.slug,c.label,c.sort_order,c.active,c.revision,
 (SELECT COUNT(*) FROM mods m WHERE m.category=c.slug AND gtmods_collection(m.name)='') FROM mod_categories c ORDER BY sort_order,label,slug`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Category{}
	for rows.Next() {
		var c Category
		if err := rows.Scan(&c.Slug, &c.Label, &c.SortOrder, &c.Active, &c.Revision, &c.ModCount); err != nil {
			return nil, err
		}
		c.Games = categoryGames(c.Slug)
		out = append(out, c)
	}
	return out, rows.Err()
}

// ValidCategory: whether the game's mods can be uploaded to the category.
func ValidCategory(ctx context.Context, db *sql.DB, game, slug string) (bool, error) {
	if !CategoryInGame(slug, game) {
		return false, nil
	}
	var ok bool
	err := db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM mod_categories WHERE slug=? AND active=1)`, slug).Scan(&ok)
	return ok, err
}
