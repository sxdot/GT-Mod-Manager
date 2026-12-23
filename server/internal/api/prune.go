package api

import (
	"context"
	"database/sql"
	"fmt"
	"log"
	"strings"
)

// A car mod keeps only its newest approved version. Once a newer version is
// approved, the older approved and rejected ones are deleted with their
// archives and screenshots, to save disk space. Versions still waiting for
// moderation stay until a moderator decides on them. Other categories keep
// every version.

// pruneOldCarVersions deletes the superseded versions of mod modID inside tx
// and returns the stored files to remove once tx is committed.
func pruneOldCarVersions(ctx context.Context, tx *sql.Tx, modID int64) ([]string, error) {
	var newest sql.NullInt64
	err := tx.QueryRowContext(ctx, `SELECT MAX(v.id) FROM mod_versions v JOIN mods m ON m.id=v.mod_id
		WHERE v.mod_id=? AND m.category='cars' AND v.status='approved'`, modID).Scan(&newest)
	if err != nil || !newest.Valid {
		return nil, err
	}
	const old = ` FROM mod_versions WHERE mod_id=? AND id<? AND status<>'pending'`
	rows, err := tx.QueryContext(ctx, `SELECT storage_path`+old+`
		UNION ALL SELECT screenshot_path FROM version_presentation WHERE screenshot_path IS NOT NULL
		AND version_id IN (SELECT id`+old+`)`, modID, newest.Int64, modID, newest.Int64)
	if err != nil {
		return nil, err
	}
	var files []string
	for rows.Next() {
		var key string
		if err = rows.Scan(&key); err != nil {
			rows.Close()
			return nil, err
		}
		files = append(files, key)
	}
	rows.Close()
	if err = rows.Err(); err != nil {
		return nil, err
	}
	var count int
	if err = tx.QueryRowContext(ctx, `SELECT COUNT(*)`+old, modID, newest.Int64).Scan(&count); err != nil || count == 0 {
		return nil, err
	}
	for _, table := range []string{"moderation_feedback", "moderation_decisions", "version_pcsx2",
		"version_presentation", "car_packages", "car_package_scans", "mod_versions"} {
		column := "version_id"
		if table == "mod_versions" {
			column = "id"
		}
		if _, err = tx.ExecContext(ctx, `DELETE FROM `+table+` WHERE `+column+` IN (SELECT id`+old+`)`,
			modID, newest.Int64); err != nil {
			return nil, fmt.Errorf("delete old versions from %s: %w", table, err)
		}
	}
	log.Printf("Old versions of car mod %d removed: %d versions, %d files", modID, count, len(files))
	return files, nil
}

// removePrunedFiles removes the files of versions deleted by a committed
// transaction. A file left behind is quarantined by the storage check at the
// next server start.
func removePrunedFiles(dataDir string, modID int64, files []string) {
	for _, key := range files {
		if err := removeStoredFile(dataDir, key); err != nil {
			log.Printf("Remove file of old version of mod %d: %v", modID, err)
		}
	}
}

// PrunedMod is one car mod that had old versions, for PruneAllOldCarVersions.
type PrunedMod struct {
	ID       int64
	Game     string
	Name     string
	Versions int
	Bytes    int64
}

// PruneAllOldCarVersions applies the one-version rule to every car mod. With
// apply false it only reports what would be deleted.
func PruneAllOldCarVersions(ctx context.Context, db *sql.DB, dataDir string, apply bool) ([]PrunedMod, error) {
	rows, err := db.QueryContext(ctx, `SELECT m.id, m.game, m.name, COUNT(*), SUM(v.size_bytes)
		FROM mod_versions v JOIN mods m ON m.id=v.mod_id
		WHERE m.category='cars' AND v.status<>'pending' AND v.id<(SELECT MAX(n.id) FROM mod_versions n
			WHERE n.mod_id=m.id AND n.status='approved')
		GROUP BY m.id ORDER BY m.id`)
	if err != nil {
		return nil, err
	}
	var mods []PrunedMod
	for rows.Next() {
		var m PrunedMod
		if err = rows.Scan(&m.ID, &m.Game, &m.Name, &m.Versions, &m.Bytes); err != nil {
			rows.Close()
			return nil, err
		}
		mods = append(mods, m)
	}
	rows.Close()
	if err = rows.Err(); err != nil || !apply {
		return mods, err
	}
	for _, m := range mods {
		tx, err := db.BeginTx(ctx, nil)
		if err != nil {
			return mods, err
		}
		// Take the write lock first: a read transaction that later writes
		// fails at once with SQLITE_BUSY while the server writes, instead
		// of waiting for the busy timeout.
		_, err = tx.ExecContext(ctx, `UPDATE mods SET id=id WHERE id=?`, m.ID)
		var files []string
		if err == nil {
			files, err = pruneOldCarVersions(ctx, tx, m.ID)
		}
		if err == nil {
			err = tx.Commit()
		}
		if err != nil {
			tx.Rollback()
			return mods, fmt.Errorf("mod %d (%s): %w", m.ID, strings.TrimSpace(m.Name), err)
		}
		removePrunedFiles(dataDir, m.ID, files)
	}
	return mods, nil
}
