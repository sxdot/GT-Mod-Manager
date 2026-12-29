package database

import (
	"context"
	"database/sql"
	"fmt"
	"slices"
	"strings"
)

// The games mods are published for, by the names the site gives them in addresses, uploads and the app's keys.
const (
	GameGT3 = "gt3r"
	GameGT4 = "gt4r"
	GameTT  = "tt-rspec" // Tourist Trophy: R-Spec
)

// ModsSchema is the mods table. Its list of games is a check SQLite cannot change in place: MigrateMods rebuilds a
// table made before the newest game.
const ModsSchema = `
	CREATE TABLE IF NOT EXISTS mods (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		user_id INTEGER NOT NULL REFERENCES users(id),
		name TEXT NOT NULL,
		slug TEXT NOT NULL,
		description TEXT NOT NULL DEFAULT '',
		game TEXT NOT NULL CHECK(` + modGames + `),
		category TEXT NOT NULL,
		status TEXT NOT NULL DEFAULT 'pending'
			CHECK(status IN ('pending', 'approved', 'rejected')),
		created_at DATETIME DEFAULT CURRENT_TIMESTAMP,
		updated_at DATETIME DEFAULT CURRENT_TIMESTAMP,
		UNIQUE(game, slug)
	);
`

const (
	modGames    = `game IN ('gt3r', 'gt4r', 'tt-rspec')`
	oldModGames = `game IN ('gt3r', 'gt4r')`
)

// ValidGame: whether mods can be uploaded for the game.
func ValidGame(game string) bool {
	return game == GameGT3 || game == GameGT4 || game == GameTT
}

// Tourist Trophy has bikes instead of cars, and three categories of its own; Tracks is every game's.
var ttCategories = []string{"bikes", "tracks", "other"}

// categoryGames are the games a category is for. One added in the editor is for the Gran Turismo games.
func categoryGames(slug string) []string {
	switch {
	case slug == "tracks":
		return []string{GameGT3, GameGT4, GameTT}
	case slices.Contains(ttCategories, slug):
		return []string{GameTT}
	}
	return []string{GameGT3, GameGT4}
}

// CategoryInGame: whether the game has the category.
func CategoryInGame(slug, game string) bool {
	return slices.Contains(categoryGames(slug), game)
}

// MigrateMods lets a mods table made before Tourist Trophy: R-Spec take its mods, by rebuilding it (the steps SQLite's
// ALTER TABLE page gives). Versions and more point at mods, so foreign keys are off on this connection meanwhile.
func MigrateMods(ctx context.Context, db *sql.DB) error {
	var definition string
	if err := db.QueryRowContext(ctx, `SELECT sql FROM sqlite_master WHERE type = 'table' AND name = 'mods'`).Scan(&definition); err != nil {
		return err
	}
	if strings.Contains(definition, "'"+GameTT+"'") {
		return nil
	}
	_, columns, ok := strings.Cut(definition, "(")
	if !ok || !strings.Contains(columns, oldModGames) {
		return fmt.Errorf("the mods table's games are not the expected ones: %s", definition)
	}
	columns = strings.Replace(columns, oldModGames, modGames, 1)
	conn, err := db.Conn(ctx)
	if err != nil {
		return err
	}
	defer conn.Close()
	if _, err := conn.ExecContext(ctx, `PRAGMA foreign_keys = OFF`); err != nil {
		return err
	}
	defer conn.ExecContext(context.Background(), `PRAGMA foreign_keys = ON`)
	tx, err := conn.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	before, err := brokenReferences(ctx, tx)
	if err != nil {
		return err
	}
	// The ids of deleted mods stay used: the highest one ever given carries over.
	var last int64
	if err := tx.QueryRowContext(ctx, `SELECT COALESCE((SELECT seq FROM sqlite_sequence WHERE name = 'mods'), 0)`).Scan(&last); err != nil {
		return err
	}
	for _, q := range []string{
		`CREATE TABLE mods_new (` + columns,
		`INSERT INTO mods_new SELECT * FROM mods`, // (the same columns in the same order)
		`DROP TABLE mods`,
		`ALTER TABLE mods_new RENAME TO mods`,
		`CREATE INDEX IF NOT EXISTS idx_mods_game ON mods(game, status)`,
		`DELETE FROM sqlite_sequence WHERE name = 'mods'`,
		fmt.Sprintf(`INSERT INTO sqlite_sequence(name, seq) VALUES ('mods', %d)`, last),
	} {
		if _, err := tx.ExecContext(ctx, q); err != nil {
			return err
		}
	}
	after, err := brokenReferences(ctx, tx)
	if err != nil {
		return err
	}
	if after > before {
		return fmt.Errorf("mods rebuild broke %d references", after-before)
	}
	return tx.Commit()
}

// LatestVersion is the newest public version of a mod, as the app compares it with the installed one.
type LatestVersion struct {
	Game     string `json:"game"`
	Slug     string `json:"slug"`
	Name     string `json:"name"`
	Category string `json:"category"`
	Version  string `json:"version"`
	ID       int64  `json:"id"`
}

// LatestVersions returns every public mod's newest version, in the catalog's order.
func LatestVersions(ctx context.Context, db *sql.DB) ([]LatestVersion, error) {
	rows, err := db.QueryContext(ctx, `
		SELECT m.game, m.slug, m.name, m.category, v.version, v.id
		FROM mods m JOIN mod_versions v ON v.id = (SELECT MAX(n.id) FROM mod_versions n WHERE n.mod_id = m.id AND n.status = 'approved')
		WHERE m.status = 'approved' AND NOT EXISTS(SELECT 1 FROM mod_editor_state e WHERE e.mod_id = m.id AND e.hidden = 1)
		ORDER BY v.id DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []LatestVersion{}
	for rows.Next() {
		var v LatestVersion
		if err := rows.Scan(&v.Game, &v.Slug, &v.Name, &v.Category, &v.Version, &v.ID); err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}
