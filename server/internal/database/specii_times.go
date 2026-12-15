package database

import (
	"context"
	"database/sql"
	_ "embed"
	"encoding/json"
	"errors"
	"slices"
	"time"
)

// SpecIITimesSchema holds the best laps GT4 SpecII Revisited players chose to upload: one row per player, track and car.
// A player is the name set in the game's Online battle menu (no account behind it, letter case aside). player_hash is a hash
// of the random id of the game that set the time, only to ban a game under any name.
const SpecIITimesSchema = `
	CREATE TABLE IF NOT EXISTS specii_times (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		player_hash TEXT NOT NULL,
		player_name TEXT NOT NULL COLLATE NOCASE,
		course TEXT NOT NULL,
		car TEXT NOT NULL,
		time_ms INTEGER NOT NULL CHECK(time_ms > 0),
		disc TEXT NOT NULL,
		game_version TEXT NOT NULL DEFAULT '',
		set_at INTEGER NOT NULL,
		UNIQUE(player_name, course, car)
	);

	CREATE INDEX IF NOT EXISTS idx_specii_times_course ON specii_times(course, time_ms, set_at, id);

	CREATE TABLE IF NOT EXISTS specii_time_bans (
		player_hash TEXT PRIMARY KEY,
		banned_at INTEGER NOT NULL
	);
`

// SpecIICourse and SpecIICar are the tracks and cars of the Spec II disc a time may be set with.
type SpecIICourse struct {
	Label string `json:"label"`
	Name  string `json:"name"`
}

type SpecIICar struct {
	Label      string `json:"label"`
	Name       string `json:"name"`
	Drivetrain string `json:"drivetrain"`
	Class      string `json:"class,omitempty"` // gt300, gt500, rally: Spec II's own categories
}

//go:embed specii_catalog.json
var speciiCatalogJSON []byte

var SpecIICourses, SpecIICars = func() ([]SpecIICourse, []SpecIICar) {
	var catalog struct {
		Courses []SpecIICourse `json:"courses"`
		Cars    []SpecIICar    `json:"cars"`
	}
	if err := json.Unmarshal(speciiCatalogJSON, &catalog); err != nil {
		panic(err)
	}
	return catalog.Courses, catalog.Cars
}()

var speciiCourseByLabel, speciiCarByLabel = func() (map[string]SpecIICourse, map[string]SpecIICar) {
	courses, cars := map[string]SpecIICourse{}, map[string]SpecIICar{}
	for _, c := range SpecIICourses {
		courses[c.Label] = c
	}
	for _, c := range SpecIICars {
		cars[c.Label] = c
	}
	return courses, cars
}()

func KnownSpecIICourse(label string) bool { _, ok := speciiCourseByLabel[label]; return ok }
func KnownSpecIICar(label string) bool    { _, ok := speciiCarByLabel[label]; return ok }

// SpecIIDiscs are the disc copies times are taken from (the game's fingerprint of the disc's files): Spec II v1.10.
var SpecIIDiscs = []string{"gt4:20cef37740c50897"}

// SpecIITopTimes is how many times a board shows.
const SpecIITopTimes = 20

var ErrSpecIIBanned = errors.New("player may not upload times")

type SpecIISubmission struct {
	PlayerHash, Name, Course, Car, Disc, Version string
	TimeMS                                       int64
}

// SubmitSpecIITime keeps the time when it is the player's best with that car on that track. saved is also true for the
// time already kept, so a request sent twice gets the same answer. rank is the kept time's place among all cars' on the track.
func SubmitSpecIITime(ctx context.Context, db *sql.DB, s SpecIISubmission, now time.Time) (saved bool, rank int, err error) {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return false, 0, err
	}
	defer tx.Rollback()
	var banned int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM specii_time_bans WHERE player_hash = ?`, s.PlayerHash).Scan(&banned); err != nil {
		return false, 0, err
	}
	if banned > 0 {
		return false, 0, ErrSpecIIBanned
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO specii_times
		(player_hash, player_name, course, car, time_ms, disc, game_version, set_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(player_name, course, car) DO UPDATE SET player_hash = excluded.player_hash, player_name = excluded.player_name, time_ms = excluded.time_ms,
			disc = excluded.disc, game_version = excluded.game_version, set_at = excluded.set_at
		WHERE excluded.time_ms < specii_times.time_ms`,
		s.PlayerHash, s.Name, s.Course, s.Car, s.TimeMS, s.Disc, s.Version, now.Unix()); err != nil {
		return false, 0, err
	}
	var kept, setAt, id int64
	if err := tx.QueryRowContext(ctx, `SELECT time_ms, set_at, id FROM specii_times WHERE player_name = ? AND course = ? AND car = ?`,
		s.Name, s.Course, s.Car).Scan(&kept, &setAt, &id); err != nil {
		return false, 0, err
	}
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) + 1 FROM specii_times WHERE course = ? AND (time_ms, set_at, id) < (?, ?, ?)`,
		s.Course, kept, setAt, id).Scan(&rank); err != nil {
		return false, 0, err
	}
	return kept == s.TimeMS, rank, tx.Commit()
}

// SpecIITimeFilter narrows a board; empty fields match everything.
type SpecIITimeFilter struct{ Course, Car, Drivetrain, Class string }

type SpecIITime struct {
	ID         int64  `json:"id"`
	Rank       int    `json:"rank"`
	Player     string `json:"player"`
	Course     string `json:"course"`
	CourseName string `json:"course_name"`
	Car        string `json:"car"`
	CarName    string `json:"car_name"`
	Drivetrain string `json:"drivetrain"`
	Class      string `json:"class,omitempty"`
	TimeMS     int64  `json:"time_ms"`
	SetAt      int64  `json:"set_at"`
}

// SpecIIBoard is a track's fastest times (SpecIITopTimes of them), or with no track the fastest time on each track by the
// tracks' names.
func SpecIIBoard(ctx context.Context, db *sql.DB, f SpecIITimeFilter) ([]SpecIITime, error) {
	out := []SpecIITime{}
	rows, err := db.QueryContext(ctx, `SELECT id, player_name, course, car, time_ms, set_at FROM specii_times
		WHERE (? = '' OR course = ?) AND (? = '' OR car = ?) ORDER BY time_ms, set_at, id`, f.Course, f.Course, f.Car, f.Car)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	seen := map[string]bool{}
	for rows.Next() {
		var t SpecIITime
		if err := rows.Scan(&t.ID, &t.Player, &t.Course, &t.Car, &t.TimeMS, &t.SetAt); err != nil {
			return nil, err
		}
		course, known := speciiCourseByLabel[t.Course]
		car, knownCar := speciiCarByLabel[t.Car]
		if !known || !knownCar || (f.Drivetrain != "" && car.Drivetrain != f.Drivetrain) || (f.Class != "" && car.Class != f.Class) {
			continue
		}
		t.CourseName, t.CarName, t.Drivetrain, t.Class = course.Name, car.Name, car.Drivetrain, car.Class
		if f.Course == "" {
			if seen[t.Course] {
				continue
			}
			seen[t.Course] = true
			t.Rank = 1
		} else {
			t.Rank = len(out) + 1
		}
		out = append(out, t)
		if f.Course != "" && len(out) == SpecIITopTimes {
			break
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if f.Course == "" {
		slices.SortFunc(out, func(a, b SpecIITime) int {
			if a.CourseName < b.CourseName {
				return -1
			}
			return 1
		})
	}
	return out, nil
}

// RemoveSpecIITime deletes a time; with ban, every time from the same game, which may upload no more. False: no such time.
func RemoveSpecIITime(ctx context.Context, db *sql.DB, id int64, ban bool, now time.Time) (bool, error) {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	var player string
	if err := tx.QueryRowContext(ctx, `SELECT player_hash FROM specii_times WHERE id = ?`, id).Scan(&player); errors.Is(err, sql.ErrNoRows) {
		return false, nil
	} else if err != nil {
		return false, err
	}
	if ban {
		if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO specii_time_bans (player_hash, banned_at) VALUES (?, ?)`, player, now.Unix()); err != nil {
			return false, err
		}
		_, err = tx.ExecContext(ctx, `DELETE FROM specii_times WHERE player_hash = ?`, player)
	} else {
		_, err = tx.ExecContext(ctx, `DELETE FROM specii_times WHERE id = ?`, id)
	}
	if err != nil {
		return false, err
	}
	return true, tx.Commit()
}
