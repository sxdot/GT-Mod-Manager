package database

import (
	"context"
	"database/sql"
	"errors"
)

// RemoteArchivesSchema: the archives kept in R2 instead of on the server's disk. A version's storage_path stays as it was
// and is the object's name too. A row whose version was deleted says that its object is still to be removed.
// remote_car_layouts: where in such an archive the cars for online races are (carpackage.Layout), by their packages' names.
const RemoteArchivesSchema = `
CREATE TABLE IF NOT EXISTS remote_archives (
 storage_path TEXT PRIMARY KEY, size_bytes INTEGER NOT NULL, moved_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
);
CREATE TABLE IF NOT EXISTS remote_car_layouts (
 storage_path TEXT NOT NULL, sha256 TEXT NOT NULL, layout TEXT NOT NULL, PRIMARY KEY(storage_path, sha256)
);
`

func IsRemoteArchive(ctx context.Context, db *sql.DB, key string, size int64) (bool, error) {
	var one int
	err := db.QueryRowContext(ctx, `SELECT 1 FROM remote_archives WHERE storage_path=? AND size_bytes=?`, key, size).Scan(&one)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	return err == nil, err
}

// RemoteArchive is an archive that is in R2 or could be.
type RemoteArchive struct {
	StoredArchive
	SHA256, Name, Version, Game string
	Addresses                   int64 // how many addresses downloaded it, in the time the download log covers
	Remote                      bool  // it is in R2
}

func remoteArchives(ctx context.Context, db *sql.DB, query string) ([]RemoteArchive, error) {
	rows, err := db.QueryContext(ctx, query)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []RemoteArchive
	for rows.Next() {
		var a RemoteArchive
		if err := rows.Scan(&a.VersionID, &a.Path, &a.Size, &a.SHA256, &a.Name, &a.Version, &a.Game, &a.Addresses, &a.Remote); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// RankedArchives gives the archives that may be in R2, and says which are, the most popular first: public mods' newest
// versions, but not those the server has yet to look into for cars and folders.
func RankedArchives(ctx context.Context, db *sql.DB) ([]RemoteArchive, error) {
	return remoteArchives(ctx, db, `
 WITH popular AS (SELECT version_id, COUNT(DISTINCT ip) AS addresses FROM download_log
  WHERE kind='mod' AND result<>'refused' GROUP BY version_id)
 SELECT v.id, v.storage_path, v.size_bytes, v.sha256, m.name, v.version, m.game, COALESCE(p.addresses,0),
  EXISTS(SELECT 1 FROM remote_archives r WHERE r.storage_path=v.storage_path) FROM mods m
 JOIN mod_versions v ON v.id=(SELECT MAX(n.id) FROM mod_versions n WHERE n.mod_id=m.id AND n.status='approved')
 LEFT JOIN popular p ON p.version_id=v.id
 WHERE m.status='approved' AND NOT EXISTS(SELECT 1 FROM mod_editor_state e WHERE e.mod_id=m.id AND e.hidden=1)
  AND (m.game<>'gt4r' OR (EXISTS(SELECT 1 FROM car_package_scans s WHERE s.version_id=v.id)
   AND EXISTS(SELECT 1 FROM version_folders f WHERE f.version_id=v.id)))
 ORDER BY 8 DESC, v.id DESC`)
}

// MovedArchives gives the archives in R2 whose versions still exist.
func MovedArchives(ctx context.Context, db *sql.DB) ([]RemoteArchive, error) {
	return remoteArchives(ctx, db, `SELECT v.id, v.storage_path, v.size_bytes, v.sha256, m.name, v.version, m.game, 0, 1
 FROM remote_archives r JOIN mod_versions v ON v.storage_path=r.storage_path JOIN mods m ON m.id=v.mod_id ORDER BY v.id`)
}

// RemoteBytes is how much is in R2, with what is still to be removed there.
func RemoteBytes(ctx context.Context, db *sql.DB) (total int64, err error) {
	err = db.QueryRowContext(ctx, `SELECT COALESCE(SUM(size_bytes),0) FROM remote_archives`).Scan(&total)
	return total, err
}

// AddRemoteArchive notes that an archive is in R2, and the layouts of its cars by their names. It says false when its
// version was deleted in the meantime.
func AddRemoteArchive(ctx context.Context, db *sql.DB, a RemoteArchive, layouts map[string]string) (bool, error) {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	res, err := tx.ExecContext(ctx, `INSERT INTO remote_archives(storage_path,size_bytes)
 SELECT storage_path, size_bytes FROM mod_versions WHERE id=? AND storage_path=? AND size_bytes=?`, a.VersionID, a.Path, a.Size)
	if err != nil {
		return false, err
	}
	if n, err := res.RowsAffected(); err != nil || n != 1 {
		return false, err
	}
	for sha, layout := range layouts {
		if _, err := tx.ExecContext(ctx, `INSERT OR REPLACE INTO remote_car_layouts(storage_path,sha256,layout) VALUES(?,?,?)`, a.Path, sha, layout); err != nil {
			return false, err
		}
	}
	return true, tx.Commit()
}

// RemoteCarLayout gives the layout of a car in an archive in R2.
func RemoteCarLayout(ctx context.Context, db *sql.DB, key, sha string) (layout string, err error) {
	err = db.QueryRowContext(ctx, `SELECT layout FROM remote_car_layouts WHERE storage_path=? AND sha256=?`, key, sha).Scan(&layout)
	return layout, err
}

// CarPackageNames gives the names of the cars found in a version's archive.
func CarPackageNames(ctx context.Context, db *sql.DB, version int64) (map[string]bool, error) {
	rows, err := db.QueryContext(ctx, `SELECT sha256 FROM car_packages WHERE version_id=?`, version)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	names := map[string]bool{}
	for rows.Next() {
		var sha string
		if err := rows.Scan(&sha); err != nil {
			return nil, err
		}
		names[sha] = true
	}
	return names, rows.Err()
}

func RemoveRemoteArchive(ctx context.Context, db *sql.DB, key string) error {
	if _, err := db.ExecContext(ctx, `DELETE FROM remote_car_layouts WHERE storage_path=?`, key); err != nil {
		return err
	}
	_, err := db.ExecContext(ctx, `DELETE FROM remote_archives WHERE storage_path=?`, key)
	return err
}

// DeletedRemoteArchives gives the objects whose versions are gone.
func DeletedRemoteArchives(ctx context.Context, db *sql.DB) ([]string, error) {
	rows, err := db.QueryContext(ctx, `SELECT storage_path FROM remote_archives r
 WHERE NOT EXISTS(SELECT 1 FROM mod_versions v WHERE v.storage_path=r.storage_path)`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var keys []string
	for rows.Next() {
		var key string
		if err := rows.Scan(&key); err != nil {
			return nil, err
		}
		keys = append(keys, key)
	}
	return keys, rows.Err()
}
