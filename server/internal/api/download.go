package api

import (
	"context"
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

	"gtmodmanager/server/internal/analytics"
	"gtmodmanager/server/internal/database"
	"gtmodmanager/server/internal/storage"
)

type DownloadAPI struct {
	Auth    *AuthAPI // lets owners and administrators download private mods
	DB      *sql.DB
	DataDir string
	Remotes storage.Buckets // hold some of the archives; none without R2
	limit   downloadLimiter

	thumbnails thumbnailCache
}

func (a *DownloadAPI) RegisterRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/v1/mods", a.catalog)
	mux.HandleFunc("GET /api/v1/mods/{game}/{slug}", a.modDetails)
	mux.HandleFunc("GET /api/v1/store/{game}", a.store)
	mux.HandleFunc("GET /api/v1/versions/{id}/download", a.Download)
	// The site asks before it starts a download, to say so on the page when one is still running.
	mux.HandleFunc("GET /api/v1/downloads/status", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		respond(w, http.StatusOK, map[string]bool{"active": a.limit.busy(addressKey(r))})
	})
	mux.HandleFunc("GET /api/v1/versions/{id}/screenshot", func(w http.ResponseWriter, r *http.Request) {
		a.screenshot(w, r, false)
	})
	mux.HandleFunc("GET /api/v1/versions/{id}/thumbnail", a.thumbnail)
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
	var size, owner, modID int64
	var private bool
	query := "SELECT v.storage_path, v.filename, v.size_bytes, m.user_id, m.id, " +
		"EXISTS(SELECT 1 FROM mod_editor_state e WHERE e.mod_id=m.id AND e.hidden=1) " +
		"FROM mod_versions v JOIN mods m ON m.id = v.mod_id WHERE v.id = ?"
	if pending {
		query += " AND v.status = 'pending'"
	} else {
		query += " AND v.status = 'approved' AND m.status = 'approved'"
	}
	err = a.DB.QueryRowContext(r.Context(), query, id).Scan(&key, &filename, &size, &owner, &modID, &private)
	if errors.Is(err, sql.ErrNoRows) {
		http.NotFound(w, r)
		return
	}
	if err != nil {
		log.Printf("Lookup download %d: %v", id, err)
		fail(w, 500, "Unable to look up archive")
		return
	}

	// A private mod looks missing to everyone but its owner and administrators.
	if !pending && private && !a.canSeePrivate(r, owner) {
		http.NotFound(w, r)
		return
	}

	disposition := mime.FormatMediaType("attachment", map[string]string{"filename": filepath.Base(filename)})
	if disposition == "" {
		disposition = "attachment"
	}
	remote, err := a.remoteFor(r.Context(), key, size)
	if err != nil {
		log.Printf("Lookup download %d: %v", id, err)
		fail(w, 500, "Unable to look up archive")
		return
	}
	if remote != nil && r.Method == http.MethodGet && followsRedirects(r) {
		a.redirect(w, r, remote, id, modID, key, disposition)
		return
	}

	// Administrators looking at submissions, and questions about a file's size, are neither limited nor logged.
	if !pending && r.Method == http.MethodGet {
		address := addressKey(r)
		entry := analytics.ModDownload{Kind: "mod", VersionID: id, Started: time.Now()}
		running := a.limit.start(r, address)
		if running == nil {
			if r.Context().Err() == nil {
				if a.limit.logRefusal(address) {
					entry.Result = analytics.DownloadRefused
					analytics.LogModDownload(a.DB, r, entry)
				}
				refuseDownload(w, r)
			}
			return
		}
		entry.Started = time.Now()
		counted := &countingWriter{ResponseWriter: w, transfer: running}
		w = counted
		defer func() {
			a.limit.end(address, running)
			if counted.status == http.StatusOK || counted.status == http.StatusPartialContent {
				entry.Bytes, entry.Result = counted.sent, counted.result()
				analytics.LogModDownload(a.DB, r, entry)
				if counted.reachedEnd(size) && !analytics.ParseUserAgent(r.UserAgent()).Bot {
					if err := database.CountModDownload(context.WithoutCancel(r.Context()), a.DB, modID); err != nil {
						log.Printf("Count download of mod %d: %v", modID, err)
					}
				}
			}
		}()
	}

	var file *os.File
	if remote == nil {
		if file, err = openStoredArchive(a.DataDir, key, size); err != nil {
			log.Printf("Open download %d: %v", id, err)
			fail(w, 503, "Archive unavailable")
			return
		}
		defer file.Close()
	}

	w.Header().Set("Content-Disposition", disposition)
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "no-store")
	if remote != nil {
		a.passThrough(w, r, remote, id, key, size)
		return
	}
	http.ServeContent(w, r, filename, time.Time{}, file)
}

func (a *DownloadAPI) canSeePrivate(r *http.Request, owner int64) bool {
	if a.Auth == nil {
		return false
	}
	user := a.Auth.SessionUser(r)
	return user != nil && (user.Role == "admin" || user.ID == owner)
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
