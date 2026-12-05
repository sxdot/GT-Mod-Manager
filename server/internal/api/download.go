package api

import (
	"database/sql"
	"errors"
	"fmt"
	"log"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"time"
)

type DownloadAPI struct {
	DB      *sql.DB
	DataDir string
}

func (a *DownloadAPI) RegisterRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/v1/mods", a.catalog)
	mux.HandleFunc("GET /api/v1/mods/{game}/{slug}", a.modDetails)
	mux.HandleFunc("GET /api/v1/versions/{id}/download", a.Download)
	mux.HandleFunc("GET /api/v1/versions/{id}/screenshot", func(w http.ResponseWriter, r *http.Request) {
		a.screenshot(w, r, false)
	})
}

func (a *DownloadAPI) Download(w http.ResponseWriter, r *http.Request) {
	a.serve(w, r, false)
}

func (a *DownloadAPI) serve(w http.ResponseWriter, r *http.Request, pending bool) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id < 1 {
		http.NotFound(w, r)
		return
	}

	var key, filename string
	var size int64
	query := "SELECT v.storage_path, v.filename, v.size_bytes " +
		"FROM mod_versions v JOIN mods m ON m.id = v.mod_id WHERE v.id = ?"
	if pending {
		query += " AND v.status = 'pending'"
	} else {
		query += " AND v.status = 'approved' AND m.status = 'approved' AND NOT EXISTS(SELECT 1 FROM mod_editor_state e WHERE e.mod_id=m.id AND e.hidden=1)"
	}
	err = a.DB.QueryRowContext(r.Context(), query, id).Scan(&key, &filename, &size)
	if errors.Is(err, sql.ErrNoRows) {
		http.NotFound(w, r)
		return
	}
	if err != nil {
		log.Printf("Lookup download %d: %v", id, err)
		fail(w, 500, "Unable to look up archive")
		return
	}

	file, err := openStoredArchive(a.DataDir, key, size)
	if err != nil {
		log.Printf("Open download %d: %v", id, err)
		fail(w, 503, "Archive unavailable")
		return
	}
	defer file.Close()

	disposition := mime.FormatMediaType("attachment", map[string]string{"filename": filepath.Base(filename)})
	if disposition == "" {
		disposition = "attachment"
	}
	w.Header().Set("Content-Disposition", disposition)
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "no-store")
	http.ServeContent(w, r, filename, time.Time{}, file)
}

func openStoredArchive(dataDir, key string, size int64) (*os.File, error) {
	name := filepath.Base(key)
	if key != filepath.Join("mods", name) || name == "." || name == ".." {
		return nil, fmt.Errorf("invalid archive path")
	}
	root, err := os.OpenRoot(filepath.Join(dataDir, "mods"))
	if err != nil {
		return nil, err
	}
	defer root.Close()
	info, err := root.Lstat(name)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Size() != size {
		return nil, fmt.Errorf("invalid stored archive")
	}
	file, err := root.Open(name)
	if err != nil {
		return nil, err
	}
	opened, err := file.Stat()
	if err != nil || !os.SameFile(info, opened) || opened.Size() != size {
		file.Close()
		return nil, fmt.Errorf("archive changed during open")
	}
	return file, nil
}
