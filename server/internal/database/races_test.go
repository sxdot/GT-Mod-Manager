package database

import (
	"context"
	"database/sql"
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
