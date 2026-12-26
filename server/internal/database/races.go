package database

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"time"
)

// RaceGames are the games a race can be for, by the id the site keeps: their names as the calendar and Discord show them.
var RaceGames = map[string]string{
	"gt3r":        "GT3-Revisited",
	"gt4r":        "GT4-Revisited",
	"gt4r-specii": "GT4 SpecII Revisited",
}

// RaceGameName is a race's game as people read it.
func RaceGameName(game string) string {
	if name, ok := RaceGames[game]; ok {
		return name
	}
	return "GT4-Revisited"
}

// raceEventsTable is race_events' definition, with %s for the table's name.
const raceEventsTable = `
	CREATE TABLE IF NOT EXISTS %s (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		user_id INTEGER NOT NULL REFERENCES users(id),
		title TEXT NOT NULL,
		game TEXT NOT NULL CHECK(game IN ('gt3r', 'gt4r', 'gt4r-specii')),
		description TEXT NOT NULL DEFAULT '',
		starts_at INTEGER NOT NULL,
		timezone TEXT NOT NULL DEFAULT 'UTC',
		organizer_name TEXT NOT NULL DEFAULT '',
		capacity INTEGER NOT NULL DEFAULT 0 CHECK(capacity >= 0),
		reminded INTEGER NOT NULL DEFAULT 0,
		created_at DATETIME DEFAULT CURRENT_TIMESTAMP
	);`

const raceEventsColumns = `id, user_id, title, game, description, starts_at, timezone, organizer_name, capacity, reminded, created_at`

var RacesSchema = fmt.Sprintf(raceEventsTable, "race_events") + `

	CREATE INDEX IF NOT EXISTS idx_race_events_start ON race_events(starts_at);

	CREATE TABLE IF NOT EXISTS race_signups (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		event_id INTEGER NOT NULL REFERENCES race_events(id) ON DELETE CASCADE,
		discord_name TEXT NOT NULL COLLATE NOCASE,
		nickname TEXT NOT NULL DEFAULT '',
		cancel_hash TEXT NOT NULL,
		created_at DATETIME DEFAULT CURRENT_TIMESTAMP,
		UNIQUE(event_id, discord_name)
	);

	CREATE TABLE IF NOT EXISTS race_reminders (
		event_id INTEGER NOT NULL REFERENCES race_events(id) ON DELETE CASCADE,
		lead_seconds INTEGER NOT NULL,
		sent_at DATETIME DEFAULT CURRENT_TIMESTAMP,
		PRIMARY KEY (event_id, lead_seconds)
	);
`

// MigrateRaces adds columns introduced after the race tables first shipped.
func MigrateRaces(ctx context.Context, db *sql.DB) error {
	var count int
	if err := db.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM pragma_table_info('race_events') WHERE name = 'organizer_name'`).Scan(&count); err != nil {
		return err
	}
	if count == 0 {
		if _, err := db.ExecContext(ctx, `ALTER TABLE race_events ADD COLUMN organizer_name TEXT NOT NULL DEFAULT ''`); err != nil {
			return err
		}
	}
	if err := db.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM pragma_table_info('race_events') WHERE name = 'timezone'`).Scan(&count); err != nil {
		return err
	}
	if count == 0 {
		if _, err := db.ExecContext(ctx, `ALTER TABLE race_events ADD COLUMN timezone TEXT NOT NULL DEFAULT 'UTC'`); err != nil {
			return err
		}
	}
	if err := db.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM pragma_table_info('race_signups') WHERE name = 'nickname'`).Scan(&count); err != nil {
		return err
	}
	if count == 0 {
		if _, err := db.ExecContext(ctx, `ALTER TABLE race_signups ADD COLUMN nickname TEXT NOT NULL DEFAULT ''`); err != nil {
			return err
		}
		// Older signups only had one name; show it as the nickname.
		if _, err := db.ExecContext(ctx, `UPDATE race_signups SET nickname = discord_name WHERE nickname = ''`); err != nil {
			return err
		}
	}
	// discord_interest marks signups the bot added from a Discord event's Interested list.
	if err := db.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM pragma_table_info('race_signups') WHERE name = 'discord_interest'`).Scan(&count); err != nil {
		return err
	}
	if count == 0 {
		if _, err := db.ExecContext(ctx, `ALTER TABLE race_signups ADD COLUMN discord_interest INTEGER NOT NULL DEFAULT 0`); err != nil {
			return err
		}
	}
	return allowSpecIIRaces(ctx, db)
}

// allowSpecIIRaces rebuilds a race_events table whose game check knows only GT3 and GT4, so a race can be for SpecII.
// SQLite cannot change a check in place. Signups and reminders point at race_events and are deleted with an event, so
// foreign keys are off on this connection while the old table is dropped (the steps SQLite's ALTER TABLE page gives).
func allowSpecIIRaces(ctx context.Context, db *sql.DB) error {
	var definition string
	if err := db.QueryRowContext(ctx, `SELECT sql FROM sqlite_master WHERE type = 'table' AND name = 'race_events'`).Scan(&definition); err != nil {
		return err
	}
	if strings.Contains(definition, "'gt4r-specii'") {
		return nil
	}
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
	// Signups and reminders of races deleted while foreign keys were off may already point nowhere; only references the
	// rebuild breaks stop it.
	before, err := brokenReferences(ctx, tx)
	if err != nil {
		return err
	}
	for _, q := range []string{
		fmt.Sprintf(raceEventsTable, "race_events_new"),
		`INSERT INTO race_events_new (` + raceEventsColumns + `) SELECT ` + raceEventsColumns + ` FROM race_events`,
		`DROP TABLE race_events`,
		`ALTER TABLE race_events_new RENAME TO race_events`,
		`CREATE INDEX IF NOT EXISTS idx_race_events_start ON race_events(starts_at)`,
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
		return fmt.Errorf("race_events rebuild broke %d references", after-before)
	}
	return tx.Commit()
}

// brokenReferences counts the rows whose foreign keys point at no row.
func brokenReferences(ctx context.Context, tx *sql.Tx) (int, error) {
	rows, err := tx.QueryContext(ctx, `PRAGMA foreign_key_check`)
	if err != nil {
		return 0, err
	}
	defer rows.Close()
	n := 0
	for rows.Next() {
		n++
	}
	return n, rows.Err()
}

type RaceSignup struct {
	ID          int64  `json:"id"`
	DiscordName string `json:"-"`        // Discord username, used only by the reminder bot
	Nickname    string `json:"nickname"` // name shown on the roster
}

type RaceEvent struct {
	ID          int64        `json:"id"`
	UserID      int64        `json:"organizer_id"`
	Organizer   string       `json:"organizer"`
	Title       string       `json:"title"`
	Game        string       `json:"game"`
	Description string       `json:"description"`
	StartsAt    int64        `json:"starts_at"`
	TimeZone    string       `json:"timezone"`
	Capacity    int          `json:"capacity"`
	Signups     []RaceSignup `json:"signups"`
}

// UpcomingRaces returns events starting after since, with their signups.
func UpcomingRaces(ctx context.Context, db *sql.DB, since time.Time) ([]RaceEvent, error) {
	return races(ctx, db, `e.starts_at >= ?`, since.Unix())
}

// FindRace returns one race with its signups, however long ago it was, or sql.ErrNoRows.
func FindRace(ctx context.Context, db *sql.DB, id int64) (RaceEvent, error) {
	events, err := races(ctx, db, `e.id = ?`, id)
	if err != nil {
		return RaceEvent{}, err
	}
	if len(events) == 0 {
		return RaceEvent{}, sql.ErrNoRows
	}
	return events[0], nil
}

func races(ctx context.Context, db *sql.DB, where string, arg int64) ([]RaceEvent, error) {
	rows, err := db.QueryContext(ctx, `
		SELECT e.id, e.user_id, COALESCE(NULLIF(e.organizer_name, ''), u.username), e.title, e.game, e.description, e.starts_at, e.timezone, e.capacity
		FROM race_events e JOIN users u ON u.id = e.user_id
		WHERE `+where+`
		ORDER BY e.starts_at, e.id LIMIT 300
	`, arg)
	if err != nil {
		return nil, err
	}
	events := []RaceEvent{}
	index := map[int64]int{}
	for rows.Next() {
		var e RaceEvent
		if err := rows.Scan(&e.ID, &e.UserID, &e.Organizer, &e.Title, &e.Game, &e.Description,
			&e.StartsAt, &e.TimeZone, &e.Capacity); err != nil {
			rows.Close()
			return nil, err
		}
		e.Signups = []RaceSignup{}
		index[e.ID] = len(events)
		events = append(events, e)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}

	signups, err := db.QueryContext(ctx, `
		SELECT s.event_id, s.id, s.discord_name, s.nickname FROM race_signups s
		JOIN race_events e ON e.id = s.event_id
		WHERE `+where+` ORDER BY s.id
	`, arg)
	if err != nil {
		return nil, err
	}
	defer signups.Close()
	for signups.Next() {
		var eventID int64
		var s RaceSignup
		if err := signups.Scan(&eventID, &s.ID, &s.DiscordName, &s.Nickname); err != nil {
			return nil, err
		}
		if i, ok := index[eventID]; ok {
			events[i].Signups = append(events[i].Signups, s)
		}
	}
	return events, signups.Err()
}

// DueRaceReminders claims the reminders that are due at now. leads must be sorted
// shortest first. For each race only the shortest lead that has been reached is
// sent; any longer leads that were reached at the same time are marked as sent,
// so a race scheduled at short notice gets one reminder rather than several.
// Reminders are recorded before they are returned so a crash never repeats DMs.
func DueRaceReminders(ctx context.Context, db *sql.DB, now time.Time, leads []time.Duration) ([]RaceEvent, error) {
	if len(leads) == 0 {
		return nil, nil
	}
	rows, err := db.QueryContext(ctx, `
		SELECT id, title, game, starts_at FROM race_events
		WHERE starts_at > ? AND starts_at <= ?
		ORDER BY id
	`, now.Unix(), now.Add(leads[len(leads)-1]).Unix())
	if err != nil {
		return nil, err
	}
	var events []RaceEvent
	for rows.Next() {
		var e RaceEvent
		if err := rows.Scan(&e.ID, &e.Title, &e.Game, &e.StartsAt); err != nil {
			rows.Close()
			return nil, err
		}
		events = append(events, e)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}

	var claimed []RaceEvent
	for _, e := range events {
		remaining := time.Unix(e.StartsAt, 0).Sub(now)
		var due []time.Duration
		for _, lead := range leads {
			if lead >= remaining {
				due = append(due, lead)
			}
		}
		if len(due) == 0 {
			continue
		}
		result, err := db.ExecContext(ctx, `
			INSERT OR IGNORE INTO race_reminders (event_id, lead_seconds) SELECT id, ? FROM race_events WHERE id=? AND starts_at=? AND starts_at>?`,
			int64(due[0].Seconds()), e.ID, e.StartsAt, now.Unix())
		if err != nil {
			return nil, err
		}
		if n, _ := result.RowsAffected(); n == 0 {
			continue // the shortest due reminder was already sent
		}
		for _, lead := range due[1:] {
			if _, err := db.ExecContext(ctx, `
				INSERT OR IGNORE INTO race_reminders (event_id, lead_seconds) SELECT id,? FROM race_events WHERE id=? AND starts_at=? AND starts_at>?`,
				int64(lead.Seconds()), e.ID, e.StartsAt, now.Unix()); err != nil {
				return nil, err
			}
		}
		names, err := db.QueryContext(ctx, `SELECT id, discord_name, nickname FROM race_signups WHERE event_id = ? ORDER BY id`, e.ID)
		if err != nil {
			return nil, err
		}
		for names.Next() {
			var s RaceSignup
			if err := names.Scan(&s.ID, &s.DiscordName, &s.Nickname); err != nil {
				names.Close()
				return nil, err
			}
			e.Signups = append(e.Signups, s)
		}
		names.Close()
		claimed = append(claimed, e)
	}
	return claimed, nil
}
