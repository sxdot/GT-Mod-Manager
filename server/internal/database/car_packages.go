package database

import (
	"context"
	"database/sql"
)

// CarPackagesSchema: the mod cars the stored archives hold, by the name an online race knows them by. (No foreign keys: a
// deleted version's rows name nothing, and its number is never used again.)
const CarPackagesSchema = `
CREATE TABLE IF NOT EXISTS car_packages (
 sha256 TEXT NOT NULL, version_id INTEGER NOT NULL, label TEXT NOT NULL, size_bytes INTEGER NOT NULL,
 PRIMARY KEY(sha256, version_id)
);
CREATE TABLE IF NOT EXISTS car_package_scans (version_id INTEGER PRIMARY KEY);
`

type StoredArchive struct {
	VersionID int64
	Path      string
	Size      int64
}

// UnscannedArchives gives the approved GT4 Revisited archives not looked into yet.
func UnscannedArchives(ctx context.Context, db *sql.DB) ([]StoredArchive, error) {
	rows, err := db.QueryContext(ctx, `SELECT v.id, v.storage_path, v.size_bytes FROM mod_versions v JOIN mods m ON m.id=v.mod_id
 WHERE m.game='gt4r' AND m.status='approved' AND v.status='approved' AND NOT EXISTS(SELECT 1 FROM car_package_scans s WHERE s.version_id=v.id) ORDER BY v.id DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []StoredArchive
	for rows.Next() {
		var a StoredArchive
		if err := rows.Scan(&a.VersionID, &a.Path, &a.Size); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

type CarPackage struct {
	SHA256, Label string
	Size          int64
}

func SaveCarPackages(ctx context.Context, db *sql.DB, version int64, packages []CarPackage) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, p := range packages {
		if _, err := tx.ExecContext(ctx, `INSERT OR REPLACE INTO car_packages(sha256,version_id,label,size_bytes) VALUES(?,?,?,?)`,
			p.SHA256, version, p.Label, p.Size); err != nil {
			return err
		}
	}
	if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO car_package_scans(version_id) VALUES(?)`, version); err != nil {
		return err
	}
	return tx.Commit()
}

// FindCarPackage gives the archive a package is in, of the mods everyone may download: none of a private mod.
func FindCarPackage(ctx context.Context, db *sql.DB, sha string) (a StoredArchive, label string, err error) {
	err = db.QueryRowContext(ctx, `SELECT v.id, v.storage_path, v.size_bytes, p.label FROM car_packages p
 JOIN mod_versions v ON v.id=p.version_id JOIN mods m ON m.id=v.mod_id
 WHERE p.sha256=? AND v.status='approved' AND m.status='approved'
 AND NOT EXISTS(SELECT 1 FROM mod_editor_state e WHERE e.mod_id=m.id AND e.hidden=1) ORDER BY v.id DESC LIMIT 1`, sha).
		Scan(&a.VersionID, &a.Path, &a.Size, &label)
	return
}

func CarPackageSize(ctx context.Context, db *sql.DB, version int64, sha string) (size int64, err error) {
	err = db.QueryRowContext(ctx, `SELECT size_bytes FROM car_packages WHERE version_id=? AND sha256=?`, version, sha).Scan(&size)
	return size, err
}
