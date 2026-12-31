package storage

import (
	"context"
	"database/sql"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"

	"golang.org/x/sys/unix"
)

var uploadFilename = regexp.MustCompile("^upload-[0-9]+[.](zip|jpg)$")

// Reconcile runs before upload routes are registered. It acquires a lock
// for the manager's lifetime so a second server cannot move active uploads.
func (m *Manager) Reconcile(ctx context.Context, db *sql.DB) (int, error) {
	if m.lock != nil {
		return 0, fmt.Errorf("storage already reconciled")
	}
	lock, err := os.OpenFile(filepath.Join(m.DataDir, ".uploads.lock"), os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return 0, err
	}
	if err := unix.Flock(int(lock.Fd()), unix.LOCK_EX|unix.LOCK_NB); err != nil {
		lock.Close()
		return 0, fmt.Errorf("lock upload storage: %w", err)
	}
	count, err := m.reconcile(ctx, db)
	if err != nil {
		lock.Close()
		return count, err
	}
	m.lock = lock
	return count, nil
}

func (m *Manager) reconcile(ctx context.Context, db *sql.DB) (int, error) {
	rows, err := db.QueryContext(ctx, "SELECT storage_path, size_bytes, "+
		"EXISTS(SELECT 1 FROM remote_archives r WHERE r.storage_path=mod_versions.storage_path) FROM mod_versions "+
		"UNION ALL SELECT path, size, 0 FROM version_pictures")
	if err != nil {
		return 0, err
	}
	defer rows.Close()

	referenced := make(map[string]bool)
	for rows.Next() {
		var key string
		var size int64
		var remote bool // kept in R2
		if err := rows.Scan(&key, &size, &remote); err != nil {
			return 0, err
		}
		if filepath.Dir(key) != "mods" || key != filepath.Join("mods", filepath.Base(key)) {
			return 0, fmt.Errorf("invalid storage path %q", key)
		}
		info, err := os.Lstat(filepath.Join(m.DataDir, key))
		if remote && os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return 0, fmt.Errorf("verify referenced file %q: %w", key, err)
		}
		if !info.Mode().IsRegular() || info.Size() != size {
			return 0, fmt.Errorf("invalid stored file %q", key)
		}
		referenced[key] = true
	}
	if err := rows.Err(); err != nil {
		return 0, err
	}

	moved := 0
	for _, dir := range []string{"mods", "uploads"} {
		err := filepath.WalkDir(filepath.Join(m.DataDir, dir), func(path string, entry fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if err := ctx.Err(); err != nil {
				return err
			}
			if entry.IsDir() {
				if path == filepath.Join(m.DataDir, dir) {
					return nil
				}
				return filepath.SkipDir
			}
			if !entry.Type().IsRegular() || !uploadFilename.MatchString(entry.Name()) ||
				referenced[filepath.Join(dir, entry.Name())] {
				return nil
			}
			dest := filepath.Join(m.DataDir, "quarantine", dir)
			if err := os.MkdirAll(dest, 0700); err != nil {
				return err
			}
			// Use a fresh name to preserve earlier quarantined artifacts.
			folder, err := os.MkdirTemp(dest, "orphan-")
			if err != nil {
				return err
			}
			if err := os.Rename(path, filepath.Join(folder, entry.Name())); err != nil {
				return err
			}
			moved++
			return nil
		})
		if err != nil {
			return moved, err
		}
	}
	return moved, nil
}
