package database

import (
	"context"
	"database/sql"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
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
		laps TEXT NOT NULL DEFAULT '',
		elapsed_ms INTEGER NOT NULL DEFAULT 0,
		tune INTEGER NOT NULL DEFAULT 0,
		stock INTEGER NOT NULL DEFAULT 1,
		set_at INTEGER NOT NULL,
		UNIQUE(player_name, course, car, stock)
	);

	CREATE INDEX IF NOT EXISTS idx_specii_times_course ON specii_times(course, time_ms, set_at, id);

	CREATE TABLE IF NOT EXISTS specii_time_bans (
		player_hash TEXT PRIMARY KEY,
		banned_at INTEGER NOT NULL
	);

	-- Times held for an administrator's look (SubmitSpecIITime): shown nowhere until approved.
	CREATE TABLE IF NOT EXISTS specii_held_times (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		player_hash TEXT NOT NULL,
		player_name TEXT NOT NULL COLLATE NOCASE,
		course TEXT NOT NULL,
		car TEXT NOT NULL,
		time_ms INTEGER NOT NULL CHECK(time_ms > 0),
		disc TEXT NOT NULL,
		game_version TEXT NOT NULL DEFAULT '',
		laps TEXT NOT NULL DEFAULT '',
		elapsed_ms INTEGER NOT NULL DEFAULT 0,
		tune INTEGER NOT NULL DEFAULT 0,
		stock INTEGER NOT NULL DEFAULT 1,
		reason TEXT NOT NULL DEFAULT '',
		set_at INTEGER NOT NULL,
		UNIQUE(player_name, course, car, stock)
	);

	-- Race tickets already used (a ticket is good for one time): kept two days, longer than a ticket lives.
	CREATE TABLE IF NOT EXISTS specii_used_tickets (
		nonce TEXT PRIMARY KEY,
		player_name TEXT NOT NULL,
		course TEXT NOT NULL,
		car TEXT NOT NULL,
		time_ms INTEGER NOT NULL,
		used_at INTEGER NOT NULL
	);
`

// MigrateSpecIITimes brings a first version's specii_times (one time per player, track and car, nothing about the run) to
// this one: a stock and a tuned time each, with the run's laps. Its times are kept as stock times; it had none when this ran
// on the live site.
func MigrateSpecIITimes(ctx context.Context, db *sql.DB) error {
	var n int
	if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM pragma_table_info('specii_times') WHERE name = 'stock'`).Scan(&n); err != nil || n > 0 {
		return err
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, q := range []string{
		`ALTER TABLE specii_times RENAME TO specii_times_v1`,
		`DROP INDEX IF EXISTS idx_specii_times_course`,
		SpecIITimesSchema,
		`INSERT INTO specii_times (id, player_hash, player_name, course, car, time_ms, disc, game_version, set_at)
			SELECT id, player_hash, player_name, course, car, time_ms, disc, game_version, set_at FROM specii_times_v1`,
		`DROP TABLE specii_times_v1`,
	} {
		if _, err := tx.ExecContext(ctx, q); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// SpecIICourse and SpecIICar are the tracks and cars of the Spec II disc a time may be set with.
type SpecIICourse struct {
	Label   string  `json:"label"`
	Name    string  `json:"name"`
	LengthM float64 `json:"length_m"` // a lap's distance on the road (gt4tool road; the bike courses: their car courses')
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

// SpecIICarName and SpecIICourseInfo name a disc's car and track; "" for one it does not have (a mod's).
func SpecIICarName(label string) string { return speciiCarByLabel[label].Name }
func SpecIICourseInfo(label string) (name string, lengthM float64) {
	c := speciiCourseByLabel[label]
	return c.Name, c.LengthM
}

// SpecIIDisc tells a disc id the game sends: "gt4:" and the fingerprint of the disc's files. The game itself starts only Spec
// II's images (made from the Online Public Beta, the USA or the Japan / South Korea one, with or without the PSP cars patch)
// and signs its uploads (official builds), so any of them is taken; the id is kept with the time.
var SpecIIDisc = regexp.MustCompile(`^gt4:[0-9a-f]{16}$`)

// SpecIITopTimes is how many times a board shows.
const SpecIITopTimes = 20

var (
	ErrSpecIIBanned     = errors.New("player may not upload times")
	ErrSpecIITicketUsed = errors.New("race ticket already used")
)

// A lap's average speed above SpecIIHoldKMH is held for a look, above SpecIIRejectKMH refused: no car in the game laps that
// fast (Motegi's oval, the fastest, is about 330 km/h on average with the quickest cars).
const (
	SpecIIHoldKMH   = 340
	SpecIIRejectKMH = 480
	// A time this much faster than the track's record (any car) is held for a look.
	SpecIIRecordJump = 0.02
)

// SpecIILapKMH is the lap's average speed (0: the track's length is not known).
func SpecIILapKMH(course string, timeMS int64) float64 {
	c, ok := speciiCourseByLabel[course]
	if !ok || c.LengthM <= 0 || timeMS <= 0 {
		return 0
	}
	return c.LengthM / (float64(timeMS) / 1000) * 3.6
}

type SpecIISubmission struct {
	PlayerHash, Name, Course, Car, Disc, Version string
	TimeMS                                       int64
	Laps                                         []int64 // every lap of the run, in order
	ElapsedMS                                    int64   // from the race's ticket to now, by the server's clock
	Nonce                                        string  // the race ticket's (empty: none; tests)
	Tune                                         int     // how the car differed from the car as sold (SpecIITune*; 0: stock)
}

// SpecIITime.Tune's bits, as the game sends them: the car's settings, its parts other than tires, its tires.
const (
	SpecIITuneSetup = 1
	SpecIITuneParts = 2
	SpecIITuneTires = 4
)

func stockOf(tune int) int {
	if tune == 0 {
		return 1
	}
	return 0
}

type SpecIIOutcome struct {
	Saved  bool   // the time (or this same time already) is on the board
	Held   bool   // waiting for an administrator (Reason)
	Rank   int    // the kept time's place on the track
	Reason string // why it is held
}

// SpecIILapList is a run's laps as stored and signed: "61234,60500".
func SpecIILapList(laps []int64) string {
	parts := make([]string, len(laps))
	for i, l := range laps {
		parts[i] = strconv.FormatInt(l, 10)
	}
	return strings.Join(parts, ",")
}

func speciiRank(ctx context.Context, tx *sql.Tx, course string, timeMS, setAt, id int64) (rank int, err error) {
	err = tx.QueryRowContext(ctx, `SELECT COUNT(*) + 1 FROM specii_times WHERE course = ? AND (time_ms, set_at, id) < (?, ?, ?)`,
		course, timeMS, setAt, id).Scan(&rank)
	return rank, err
}

// SubmitSpecIITime keeps the time when it is the player's best with that car on that track, or holds it for an administrator
// when it is suspicious: an average speed over SpecIIHoldKMH, or SpecIIRecordJump faster than the track's record. Saved is also
// true for the time already kept, so a request sent twice gets the same answer. A race ticket is good for one time.
func SubmitSpecIITime(ctx context.Context, db *sql.DB, s SpecIISubmission, now time.Time) (out SpecIIOutcome, err error) {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return out, err
	}
	defer tx.Rollback()
	var banned int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM specii_time_bans WHERE player_hash = ?`, s.PlayerHash).Scan(&banned); err != nil {
		return out, err
	}
	if banned > 0 {
		return out, ErrSpecIIBanned
	}
	if s.Nonce != "" {
		if _, err := tx.ExecContext(ctx, `DELETE FROM specii_used_tickets WHERE used_at < ?`, now.Add(-48*time.Hour).Unix()); err != nil {
			return out, err
		}
		var name, course, car string
		var timeMS int64
		err := tx.QueryRowContext(ctx, `SELECT player_name, course, car, time_ms FROM specii_used_tickets WHERE nonce = ?`, s.Nonce).Scan(&name, &course, &car, &timeMS)
		switch {
		case errors.Is(err, sql.ErrNoRows):
			if _, err := tx.ExecContext(ctx, `INSERT INTO specii_used_tickets (nonce, player_name, course, car, time_ms, used_at) VALUES (?, ?, ?, ?, ?, ?)`,
				s.Nonce, s.Name, s.Course, s.Car, s.TimeMS, now.Unix()); err != nil {
				return out, err
			}
		case err != nil:
			return out, err
		case !strings.EqualFold(name, s.Name) || course != s.Course || car != s.Car || timeMS != s.TimeMS:
			return out, ErrSpecIITicketUsed // (the same upload sent again is answered again)
		}
	}
	// A time no faster than the one kept changes nothing.
	var kept, setAt, id int64
	err = tx.QueryRowContext(ctx, `SELECT time_ms, set_at, id FROM specii_times WHERE player_name = ? AND course = ? AND car = ? AND stock = ?`,
		s.Name, s.Course, s.Car, stockOf(s.Tune)).Scan(&kept, &setAt, &id)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return out, err
	}
	if err == nil && kept <= s.TimeMS {
		out.Saved = kept == s.TimeMS
		out.Rank, err = speciiRank(ctx, tx, s.Course, kept, setAt, id)
		if err != nil {
			return out, err
		}
		return out, tx.Commit()
	}
	if kmh := SpecIILapKMH(s.Course, s.TimeMS); kmh > SpecIIHoldKMH {
		out.Reason = fmt.Sprintf("average %.0f km/h", kmh)
	} else {
		var record sql.NullInt64
		if err := tx.QueryRowContext(ctx, `SELECT MIN(time_ms) FROM specii_times WHERE course = ? AND stock = ?`, s.Course, stockOf(s.Tune)).Scan(&record); err != nil {
			return out, err
		}
		if record.Valid && float64(s.TimeMS) < float64(record.Int64)*(1-SpecIIRecordJump) {
			out.Reason = fmt.Sprintf("%.1f%% faster than the track record", (1-float64(s.TimeMS)/float64(record.Int64))*100)
		}
	}
	if out.Reason != "" {
		if _, err := tx.ExecContext(ctx, `INSERT INTO specii_held_times
			(player_hash, player_name, course, car, time_ms, disc, game_version, laps, elapsed_ms, tune, stock, reason, set_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
			ON CONFLICT(player_name, course, car, stock) DO UPDATE SET player_hash = excluded.player_hash, player_name = excluded.player_name,
				time_ms = excluded.time_ms, disc = excluded.disc, game_version = excluded.game_version, laps = excluded.laps,
				elapsed_ms = excluded.elapsed_ms, tune = excluded.tune, reason = excluded.reason, set_at = excluded.set_at
			WHERE excluded.time_ms <= specii_held_times.time_ms`,
			s.PlayerHash, s.Name, s.Course, s.Car, s.TimeMS, s.Disc, s.Version, SpecIILapList(s.Laps), s.ElapsedMS, s.Tune, stockOf(s.Tune), out.Reason, now.Unix()); err != nil {
			return out, err
		}
		out.Held = true
		return out, tx.Commit()
	}
	if err := keepSpecIITime(ctx, tx, s, SpecIILapList(s.Laps), now.Unix()); err != nil {
		return out, err
	}
	if err := tx.QueryRowContext(ctx, `SELECT set_at, id FROM specii_times WHERE player_name = ? AND course = ? AND car = ? AND stock = ?`,
		s.Name, s.Course, s.Car, stockOf(s.Tune)).Scan(&setAt, &id); err != nil {
		return out, err
	}
	out.Saved = true
	out.Rank, err = speciiRank(ctx, tx, s.Course, s.TimeMS, setAt, id)
	if err != nil {
		return out, err
	}
	return out, tx.Commit()
}

func keepSpecIITime(ctx context.Context, tx *sql.Tx, s SpecIISubmission, laps string, setAt int64) error {
	_, err := tx.ExecContext(ctx, `INSERT INTO specii_times
		(player_hash, player_name, course, car, time_ms, disc, game_version, laps, elapsed_ms, tune, stock, set_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(player_name, course, car, stock) DO UPDATE SET player_hash = excluded.player_hash, player_name = excluded.player_name, time_ms = excluded.time_ms,
			disc = excluded.disc, game_version = excluded.game_version, laps = excluded.laps, elapsed_ms = excluded.elapsed_ms, tune = excluded.tune, set_at = excluded.set_at
		WHERE excluded.time_ms < specii_times.time_ms`,
		s.PlayerHash, s.Name, s.Course, s.Car, s.TimeMS, s.Disc, s.Version, laps, s.ElapsedMS, s.Tune, stockOf(s.Tune), setAt)
	return err
}

// SpecIIHeldTime is a time waiting for an administrator.
type SpecIIHeldTime struct {
	SpecIITime
	Laps      string `json:"laps"`
	ElapsedMS int64  `json:"elapsed_ms"`
	Version   string `json:"version"`
	Reason    string `json:"reason"`
}

func SpecIIHeldTimes(ctx context.Context, db *sql.DB) ([]SpecIIHeldTime, error) {
	out := []SpecIIHeldTime{}
	rows, err := db.QueryContext(ctx, `SELECT id, player_name, course, car, time_ms, set_at, laps, elapsed_ms, game_version, reason, tune
		FROM specii_held_times ORDER BY set_at, id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var t SpecIIHeldTime
		if err := rows.Scan(&t.ID, &t.Player, &t.Course, &t.Car, &t.TimeMS, &t.SetAt, &t.Laps, &t.ElapsedMS, &t.Version, &t.Reason, &t.Tune); err != nil {
			return nil, err
		}
		course, car := speciiCourseByLabel[t.Course], speciiCarByLabel[t.Car]
		t.CourseName, t.CarName, t.Drivetrain, t.Class = course.Name, car.Name, car.Drivetrain, car.Class
		out = append(out, t)
	}
	return out, rows.Err()
}

// ReviewSpecIIHeldTime puts a held time on the board (approve) or deletes it; with ban, also every time from the same game,
// which may upload no more. False: no such held time.
func ReviewSpecIIHeldTime(ctx context.Context, db *sql.DB, id int64, approve, ban bool, now time.Time) (bool, error) {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	var s SpecIISubmission
	var laps string
	var setAt int64
	if err := tx.QueryRowContext(ctx, `SELECT player_hash, player_name, course, car, time_ms, disc, game_version, laps, elapsed_ms, tune, set_at
		FROM specii_held_times WHERE id = ?`, id).Scan(&s.PlayerHash, &s.Name, &s.Course, &s.Car, &s.TimeMS, &s.Disc, &s.Version, &laps, &s.ElapsedMS, &s.Tune, &setAt); errors.Is(err, sql.ErrNoRows) {
		return false, nil
	} else if err != nil {
		return false, err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM specii_held_times WHERE id = ?`, id); err != nil {
		return false, err
	}
	if approve {
		if err := keepSpecIITime(ctx, tx, s, laps, setAt); err != nil {
			return false, err
		}
	} else if ban {
		if err := banSpecIIPlayer(ctx, tx, s.PlayerHash, now); err != nil {
			return false, err
		}
	}
	return true, tx.Commit()
}

func banSpecIIPlayer(ctx context.Context, tx *sql.Tx, player string, now time.Time) error {
	if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO specii_time_bans (player_hash, banned_at) VALUES (?, ?)`, player, now.Unix()); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM specii_held_times WHERE player_hash = ?`, player); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, `DELETE FROM specii_times WHERE player_hash = ?`, player)
	return err
}

// SpecIITimeFilter narrows a board; empty fields match everything.
type SpecIITimeFilter struct {
	Course, Car, Drivetrain, Class string
	Tune                           string // "stock", "tuned" or "" (both)
	PerTrack                       int    // with no Course: each track's this many fastest (0 or 1: its fastest; at most SpecIITopTimes)
	Details                        bool   // each time's laps and run length too (administrators)
}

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
	Tune       int    `json:"tune"`                 // SpecIITune* bits; 0: stock
	Laps       string `json:"laps,omitempty"`       // administrators only (SpecIITimeFilter.Details)
	ElapsedMS  int64  `json:"elapsed_ms,omitempty"` // (the same)
}

// SpecIIBoard is a track's fastest times (SpecIITopTimes of them), or with no track the fastest time on each track by the
// tracks' names.
func SpecIIBoard(ctx context.Context, db *sql.DB, f SpecIITimeFilter) ([]SpecIITime, error) {
	out := []SpecIITime{}
	rows, err := db.QueryContext(ctx, `SELECT id, player_name, course, car, time_ms, set_at, laps, elapsed_ms, tune FROM specii_times
		WHERE (? = '' OR course = ?) AND (? = '' OR car = ?) AND (? = '' OR stock = (? = 'stock')) ORDER BY time_ms, set_at, id`,
		f.Course, f.Course, f.Car, f.Car, f.Tune, f.Tune)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	perTrack := min(max(f.PerTrack, 1), SpecIITopTimes)
	shown := map[string]int{} // (with no course: each track's times so far)
	for rows.Next() {
		var t SpecIITime
		if err := rows.Scan(&t.ID, &t.Player, &t.Course, &t.Car, &t.TimeMS, &t.SetAt, &t.Laps, &t.ElapsedMS, &t.Tune); err != nil {
			return nil, err
		}
		course, known := speciiCourseByLabel[t.Course]
		car, knownCar := speciiCarByLabel[t.Car]
		if !known || !knownCar || (f.Drivetrain != "" && car.Drivetrain != f.Drivetrain) || (f.Class != "" && car.Class != f.Class) {
			continue
		}
		t.CourseName, t.CarName, t.Drivetrain, t.Class = course.Name, car.Name, car.Drivetrain, car.Class
		if !f.Details {
			t.Laps, t.ElapsedMS = "", 0
		}
		if f.Course == "" {
			if shown[t.Course] == perTrack {
				continue
			}
			shown[t.Course]++
			t.Rank = shown[t.Course]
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
		// By track, each track's times in their order (fastest first).
		slices.SortStableFunc(out, func(a, b SpecIITime) int { return strings.Compare(a.CourseName, b.CourseName) })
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
		err = banSpecIIPlayer(ctx, tx, player, now)
	} else {
		_, err = tx.ExecContext(ctx, `DELETE FROM specii_times WHERE id = ?`, id)
	}
	if err != nil {
		return false, err
	}
	return true, tx.Commit()
}
