package database

import (
	"database/sql"
	"encoding/json"
)

const RaceDiscordSchema = `
CREATE TABLE IF NOT EXISTS race_announcement_messages (
 event_id INTEGER PRIMARY KEY, channel_id TEXT NOT NULL, message_id TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS race_discord_jobs (
 id INTEGER PRIMARY KEY AUTOINCREMENT,event_id INTEGER NOT NULL,kind TEXT NOT NULL,
 before_json TEXT NOT NULL,after_json TEXT NOT NULL,attempts INTEGER NOT NULL DEFAULT 0,
 next_attempt INTEGER NOT NULL DEFAULT 0,status TEXT NOT NULL DEFAULT 'pending',
 notice_id TEXT NOT NULL DEFAULT '',last_error TEXT NOT NULL DEFAULT '',
 created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,completed_at DATETIME
);
CREATE TABLE IF NOT EXISTS race_scheduled_events (
 event_id INTEGER PRIMARY KEY, guild_id TEXT NOT NULL, scheduled_id TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS race_event_posts (
 event_id INTEGER PRIMARY KEY, channel_id TEXT NOT NULL, message_id TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_race_discord_pending ON race_discord_jobs(status,next_attempt,id);
CREATE INDEX IF NOT EXISTS idx_race_discord_event ON race_discord_jobs(event_id,id);
`

// QueueRaceDiscord is committed with the calendar edit, so notifications survive a restart.
func QueueRaceDiscord(tx *sql.Tx, kind string, before, after RaceEvent) error {
	b, err := json.Marshal(before)
	if err != nil {
		return err
	}
	a, err := json.Marshal(after)
	if err != nil {
		return err
	}
	id := after.ID
	if id == 0 {
		id = before.ID
	}
	_, err = tx.Exec(`INSERT INTO race_discord_jobs(event_id,kind,before_json,after_json) VALUES(?,?,?,?)`, id, kind, string(b), string(a))
	return err
}
