package database

import (
	"context"
	"database/sql"
)

// mod_downloads counts each mod's finished downloads since December 26, 2026, when the site began to record them. It
// is apart from the download log, which is cleared after two weeks, and from mod_versions, whose old rows go away.
const modDownloadsSchema = `
	CREATE TABLE IF NOT EXISTS mod_downloads (
		mod_id INTEGER PRIMARY KEY,
		downloads INTEGER NOT NULL DEFAULT 0
	);
`

// CountModDownload adds one finished download to a mod.
func CountModDownload(ctx context.Context, db *sql.DB, modID int64) error {
	_, err := db.ExecContext(ctx, `INSERT INTO mod_downloads (mod_id, downloads) VALUES (?, 1)
		ON CONFLICT(mod_id) DO UPDATE SET downloads = downloads + 1`, modID)
	return err
}

// MigrateModDownloads starts the counters with the finished downloads the log already has.
func MigrateModDownloads(ctx context.Context, db *sql.DB) error {
	_, err := db.ExecContext(ctx, `INSERT INTO mod_downloads (mod_id, downloads)
		SELECT v.mod_id, COUNT(*) FROM download_log d JOIN mod_versions v ON v.id = d.version_id
		WHERE d.kind = 'mod' AND d.result = 'complete' AND d.ranged = 0
		  AND NOT EXISTS (SELECT 1 FROM mod_downloads)
		GROUP BY v.mod_id`)
	return err
}
