package database

import (
	"context"
	"path/filepath"
	"testing"

	_ "modernc.org/sqlite"
)

// The list from the settings is taken over once, by a database made before the flag; after that the CMS decides.
func TestMigrateUsersTrusted(t *testing.T) {
	db, err := Open(filepath.Join(t.TempDir(), "users.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx := context.Background()
	if _, err := db.Exec(`CREATE TABLE users (id INTEGER PRIMARY KEY, username TEXT, moderator INTEGER NOT NULL DEFAULT 0);
		INSERT INTO users VALUES (1,'Driver',1),(2,'Other',0),(3,'Third',0)`); err != nil {
		t.Fatal(err)
	}
	check := func(want ...bool) {
		t.Helper()
		for i, w := range want {
			if got, err := IsTrusted(ctx, db, int64(i+1)); err != nil || got != w {
				t.Fatalf("user %d trusted=%t, want %t: %v", i+1, got, w, err)
			}
		}
	}
	if err := MigrateUsers(ctx, db, []string{" driver ", "", "nobody", "THIRD"}); err != nil {
		t.Fatal(err)
	}
	check(true, false, true)
	var moderator bool
	if err := db.QueryRow(`SELECT moderator FROM users WHERE id=1`).Scan(&moderator); err != nil || !moderator {
		t.Fatal("moderator lost", err)
	}
	if _, err := db.Exec(`UPDATE users SET trusted=0 WHERE id=1`); err != nil {
		t.Fatal(err)
	}
	if err := MigrateUsers(ctx, db, []string{"driver", "other"}); err != nil {
		t.Fatal(err)
	}
	check(false, false, true)

	// A table from before both flags.
	if _, err := db.Exec(`DROP TABLE users; CREATE TABLE users (id INTEGER PRIMARY KEY, username TEXT); INSERT INTO users VALUES (1,'Driver')`); err != nil {
		t.Fatal(err)
	}
	if err := MigrateUsers(ctx, db, []string{"Driver"}); err != nil {
		t.Fatal(err)
	}
	check(true)
}
