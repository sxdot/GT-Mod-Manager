package database

import (
	"context"
	"database/sql"
	"path/filepath"
	"strings"
	"testing"
	"time"

	_ "modernc.org/sqlite"
)

func TestDueRaceReminders(t *testing.T) {
	ctx := context.Background()
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	if _, err := db.Exec(`CREATE TABLE users (id INTEGER PRIMARY KEY, username TEXT);
		INSERT INTO users VALUES (1, 'org');` + RacesSchema); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2027, 1, 1, 12, 0, 0, 0, time.UTC)
	add := func(id int64, in time.Duration) {
		if _, err := db.Exec(`INSERT INTO race_events (id, user_id, title, game, starts_at) VALUES (?, 1, 'r', 'gt4r', ?)`,
			id, now.Add(in).Unix()); err != nil {
			t.Fatal(err)
		}
	}
	add(1, 48*time.Hour) // far ahead
	add(2, 20*time.Hour) // inside 24h only
	add(3, 2*time.Hour)  // scheduled late: 24h and 12h both reached at once
	add(4, -time.Minute) // already started
	leads := []time.Duration{30 * time.Minute, 12 * time.Hour, 24 * time.Hour}

	ids := func(at time.Time) []int64 {
		events, err := DueRaceReminders(ctx, db, at, leads)
		if err != nil {
			t.Fatal(err)
		}
		var out []int64
		for _, e := range events {
			out = append(out, e.ID)
		}
		return out
	}
	expect := func(label string, got []int64, want ...int64) {
		t.Helper()
		if len(got) != len(want) {
			t.Fatalf("%s: got %v, want %v", label, got, want)
		}
		for i := range got {
			if got[i] != want[i] {
				t.Fatalf("%s: got %v, want %v", label, got, want)
			}
		}
	}

	expect("first pass", ids(now), 2, 3) // one reminder each
	expect("same minute", ids(now))      // nothing repeats
	expect("race 2 at 12h", ids(now.Add(8*time.Hour)), 2)
	expect("race 3 at 30m", ids(now.Add(90*time.Minute)), 3)
	expect("race 3 again", ids(now.Add(100*time.Minute)))
	expect("race 1 at 24h", ids(now.Add(24*time.Hour)), 1)
}

// A race table from before SpecII races is rebuilt to allow them, keeping its events' signups and reminders.
func TestMigrateRacesAllowsSpecII(t *testing.T) {
	ctx := context.Background()
	db, err := sql.Open("sqlite", filepath.Join(t.TempDir(), "races.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	old := strings.Replace(RacesSchema, "'gt3r', 'gt4r', 'gt4r-specii'", "'gt3r', 'gt4r'", 1)
	if _, err := db.Exec(`PRAGMA foreign_keys = ON; CREATE TABLE users (id INTEGER PRIMARY KEY, username TEXT);
		INSERT INTO users VALUES (1, 'org');` + old + `
		INSERT INTO race_events (id, user_id, title, game, starts_at, organizer_name) VALUES (7, 1, 'Clubman Cup', 'gt3r', 1800000000, 'Org');
		INSERT INTO race_signups (event_id, discord_name, nickname, cancel_hash) VALUES (7, 'driver', 'Driver', 'h');
		INSERT INTO race_reminders (event_id, lead_seconds) VALUES (7, 1800);
		-- the live site's: signups of a race deleted while foreign keys were off
		PRAGMA foreign_keys = OFF;
		INSERT INTO race_signups (event_id, discord_name, nickname, cancel_hash) VALUES (3, 'gone', 'Gone', 'h');
		PRAGMA foreign_keys = ON;`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO race_events (user_id, title, game, starts_at) VALUES (1, 's', 'gt4r-specii', 1)`); err == nil {
		t.Fatal("the old table took a SpecII race")
	}
	for range 2 { // the second run has nothing to do
		if err := MigrateRaces(ctx, db); err != nil {
			t.Fatal(err)
		}
	}
	var title, game, organizer string
	var signups, reminders, index int
	if err := db.QueryRow(`SELECT title, game, organizer_name, (SELECT COUNT(*) FROM race_signups), (SELECT COUNT(*) FROM race_reminders),
			(SELECT COUNT(*) FROM sqlite_master WHERE name = 'idx_race_events_start') FROM race_events WHERE id = 7`).
		Scan(&title, &game, &organizer, &signups, &reminders, &index); err != nil {
		t.Fatal(err)
	}
	if title != "Clubman Cup" || game != "gt3r" || organizer != "Org" || signups != 2 || reminders != 1 || index != 1 {
		t.Fatalf("after the rebuild: %q %q %q, %d signups, %d reminders, index %d", title, game, organizer, signups, reminders, index)
	}
	if _, err := db.Exec(`INSERT INTO race_events (user_id, title, game, starts_at) VALUES (1, 's', 'gt4r-specii', 1)`); err != nil {
		t.Fatalf("a SpecII race: %v", err)
	}
	// foreign keys are back on, and still point at race_events: deleting the event deletes its signups
	if _, err := db.Exec(`DELETE FROM race_events WHERE id = 7`); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRow(`SELECT COUNT(*) FROM race_signups WHERE event_id = 7`).Scan(&signups); err != nil || signups != 0 {
		t.Fatalf("signups left after their event was deleted: %d %v", signups, err)
	}
	if RaceGameName("gt4r-specii") != "GT4 SpecII Revisited" || RaceGameName("gt3r") != "GT3-Revisited" {
		t.Fatal("race game names")
	}
}
