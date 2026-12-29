package database

import (
	"context"
	"database/sql"
	"path/filepath"
	"strings"
	"testing"

	_ "modernc.org/sqlite"
)

func TestMigrateMods(t *testing.T) {
	ctx := context.Background()
	db, err := sql.Open("sqlite", filepath.Join(t.TempDir(), "old.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	exec := func(q string) {
		t.Helper()
		if _, err := db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	old := strings.Replace(ModsSchema, modGames, oldModGames, 1)
	if old == ModsSchema {
		t.Fatal("no old table to migrate")
	}
	exec(`PRAGMA foreign_keys = ON; CREATE TABLE users (id INTEGER PRIMARY KEY, username TEXT); INSERT INTO users VALUES (1, 'ann');` + old + `
		CREATE INDEX idx_mods_game ON mods(game, status);
		CREATE TABLE mod_versions (id INTEGER PRIMARY KEY, mod_id INTEGER NOT NULL REFERENCES mods(id), version TEXT, status TEXT);
		INSERT INTO mods(id, user_id, name, slug, description, game, category, status) VALUES
			(3, 1, 'Car', 'car', 'Fast', 'gt4r', 'cars', 'approved'), (9, 1, 'Gone', 'gone', '', 'gt3r', 'cars', 'approved');
		DELETE FROM mods WHERE id = 9;
		INSERT INTO mod_versions VALUES (5, 3, '1.0', 'approved'), (6, 3, '1.1', 'approved'), (7, 3, '1.2', 'pending');` + CMSSchema)
	bike := `INSERT INTO mods(user_id, name, slug, game, category, status) VALUES (1, 'Bike', 'bike', 'tt-rspec', 'bikes', 'approved')`
	if _, err := db.Exec(bike); err == nil {
		t.Fatal("the old table took a Tourist Trophy mod")
	}
	for range 2 { // the second run has nothing to do
		if err := MigrateMods(ctx, db); err != nil {
			t.Fatal(err)
		}
	}
	var name, description string
	if err := db.QueryRow(`SELECT name, description FROM mods WHERE id = 3`).Scan(&name, &description); err != nil || name != "Car" || description != "Fast" {
		t.Fatalf("mod after the rebuild: %q %q %v", name, description, err)
	}
	exec(bike)
	var id int64
	if err := db.QueryRow(`SELECT id FROM mods WHERE slug = 'bike'`).Scan(&id); err != nil || id != 10 {
		t.Fatalf("the new mod has id %d (%v), want 10: a deleted mod's id is not used again", id, err)
	}
	if _, err := db.Exec(`DELETE FROM mods WHERE id = 3`); err == nil {
		t.Fatal("versions no longer keep their mod")
	}
	if _, err := db.Exec(`INSERT INTO mods(user_id, name, slug, game, category) VALUES (1, 'x', 'x', 'gt5', 'cars')`); err == nil {
		t.Fatal("the new table takes unknown games")
	}
	exec(`INSERT INTO mod_versions VALUES (8, 10, '0.1', 'approved')`)
	latest, err := LatestVersions(ctx, db)
	if err != nil || len(latest) != 2 || latest[0].Slug != "bike" || latest[0].Game != GameTT || latest[1].Version != "1.1" || latest[1].ID != 6 {
		t.Fatalf("latest versions: %+v %v", latest, err)
	}
	exec(`INSERT INTO mod_editor_state(mod_id, hidden) VALUES (3, 1)`)
	if latest, err = LatestVersions(ctx, db); err != nil || len(latest) != 1 {
		t.Fatalf("a hidden mod is listed: %+v %v", latest, err)
	}
	for _, c := range []struct {
		game, category string
		want           bool
	}{{"tt-rspec", "bikes", true}, {"tt-rspec", "tracks", true}, {"tt-rspec", "other", true}, {"tt-rspec", "cars", false},
		{"gt4r", "tracks", true}, {"gt4r", "cars", true}, {"gt4r", "bikes", false}, {"gt3r", "other", false}} {
		if ok, err := ValidCategory(ctx, db, c.game, c.category); err != nil || ok != c.want {
			t.Errorf("%s in %s: %v %v", c.category, c.game, ok, err)
		}
	}
}
