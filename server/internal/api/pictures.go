package api

import (
	"context"
	"database/sql"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
)

// A version has up to maxPictures pictures. The first is in version_presentation, where the desktop app and the
// lists look for it; the others are in version_screenshots. The view version_pictures has them all.
const maxPictures = 5

type storedPicture struct {
	key  string // relative to the data folder
	size int64
}

type contextQuerier interface {
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
}

func versionPictures(ctx context.Context, q contextQuerier, versionID int64) ([]storedPicture, error) {
	rows, err := q.QueryContext(ctx, `SELECT path, size FROM version_pictures WHERE version_id=? ORDER BY position`, versionID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var pictures []storedPicture
	for rows.Next() {
		var p storedPicture
		if err := rows.Scan(&p.key, &p.size); err != nil {
			return nil, err
		}
		pictures = append(pictures, p)
	}
	return pictures, rows.Err()
}

// saveVersionPictures makes pictures the version's pictures. Its version_presentation row must exist.
func saveVersionPictures(ctx context.Context, tx *sql.Tx, versionID int64, pictures []storedPicture) error {
	if _, err := tx.ExecContext(ctx, `DELETE FROM version_screenshots WHERE version_id=?`, versionID); err != nil {
		return err
	}
	var key any
	var size int64
	if len(pictures) > 0 {
		key, size = pictures[0].key, pictures[0].size
	}
	if _, err := tx.ExecContext(ctx, `UPDATE version_presentation SET screenshot_path=?,screenshot_size=? WHERE version_id=?`,
		key, size, versionID); err != nil {
		return err
	}
	for i := 1; i < len(pictures); i++ {
		if _, err := tx.ExecContext(ctx, `INSERT INTO version_screenshots(version_id,position,path,size) VALUES(?,?,?,?)`,
			versionID, i+1, pictures[i].key, pictures[i].size); err != nil {
			return err
		}
	}
	return nil
}

// stagePictures reads pictures of these sizes from body into the uploads folder. before runs ahead of each one.
// On an error nothing is left behind.
func stagePictures(body io.Reader, sizes []int64, dataDir string, before func() error) (staged []storedPicture, err error) {
	defer func() {
		if err != nil {
			removeStaged(dataDir, staged)
			staged = nil
		}
	}()
	for _, size := range sizes {
		if err = before(); err != nil {
			return staged, err
		}
		temp, stored, err := stageScreenshot(body, size, filepath.Join(dataDir, "uploads"))
		if err != nil {
			return staged, err
		}
		staged = append(staged, storedPicture{filepath.Join("mods", filepath.Base(temp)), stored})
	}
	return staged, nil
}

func removeStaged(dataDir string, pictures []storedPicture) {
	for _, p := range pictures {
		os.Remove(filepath.Join(dataDir, "uploads", filepath.Base(p.key)))
	}
}

// publishPictures links staged pictures into the mods folder. undo removes them again, also after an error.
func publishPictures(dataDir string, pictures []storedPicture) (undo func(), err error) {
	var linked []string
	undo = func() {
		for _, name := range linked {
			os.Remove(name)
		}
	}
	for _, p := range pictures {
		name := filepath.Join(dataDir, p.key)
		if err := os.Link(filepath.Join(dataDir, "uploads", filepath.Base(p.key)), name); err != nil {
			return undo, err
		}
		linked = append(linked, name)
	}
	return undo, nil
}

func syncFolder(path string) error {
	folder, err := os.Open(path)
	if err != nil {
		return err
	}
	defer folder.Close()
	return folder.Sync()
}

// pictureNumber is the ?picture= of a request: 1, the first picture, unless given. 0 is no such picture.
func pictureNumber(r *http.Request) int {
	raw := r.URL.Query().Get("picture")
	if raw == "" {
		return 1
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n < 1 || n > maxPictures {
		return 0
	}
	return n
}
