package api

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"gtmodmanager/server/internal/archive"
	"gtmodmanager/server/internal/auth"
	"gtmodmanager/server/internal/database"
	"gtmodmanager/server/internal/storage"
)

type UploadAPI struct {
	Auth    *AuthAPI
	Storage *storage.Manager
}

var uploadSlugPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{1,79}$`)
var uploadVersionPattern = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._-]{0,39}$`)

func (a *UploadAPI) RegisterRoutes(mux *http.ServeMux) {
	mux.HandleFunc("POST /api/v1/mods/upload", a.Upload)
}

func (a *UploadAPI) Upload(w http.ResponseWriter, r *http.Request) {
	if !a.Auth.validOrigin(r) ||
		r.Header.Get("X-GTMods-Upload") != "1" {
		fail(w, 403, "Invalid request origin")
		return
	}

	cookie, err := r.Cookie(cookieName)
	if err != nil {
		fail(w, 401, "Authentication required")
		return
	}

	user, err := database.FindSessionUser(
		r.Context(),
		a.Auth.DB,
		auth.HashSessionToken(cookie.Value),
	)

	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			fail(w, 401, "Invalid or expired session")
		} else {
			fail(w, 500, "Authentication failed")
		}
		return
	}

	if user.Role != "admin" && user.Role != "contributor" {
		fail(w, 403, "Upload permission denied")
		return
	}

	if r.Header.Get("Content-Type") != "application/zip" {
		fail(w, 415, "Only ZIP archives are supported")
		return
	}

	q := r.URL.Query()

	name := strings.TrimSpace(q.Get("name"))
	slug := strings.TrimSpace(q.Get("slug"))
	game := q.Get("game")
	category := q.Get("category")
	version := strings.TrimSpace(q.Get("version"))
	description := strings.TrimSpace(q.Get("description"))
	changelog := strings.TrimSpace(q.Get("changelog"))

	if len(name) < 2 || len(name) > 120 ||
		!uploadSlugPattern.MatchString(slug) ||
		!uploadVersionPattern.MatchString(version) ||
		len(description) > 8000 ||
		len(changelog) > 4000 {
		fail(w, 400, "Invalid mod metadata")
		return
	}

	if game != "gt3r" && game != "gt4r" {
		fail(w, 400, "Unsupported game")
		return
	}

	switch category {
	case "textures", "liveries", "cars", "tracks",
		"audio", "gameplay", "utilities":
	default:
		fail(w, 400, "Invalid category")
		return
	}

	size := r.ContentLength

	if size <= 0 {
		fail(w, 411, "Content-Length is required")
		return
	}

	if size > a.Storage.MaxUpload {
		fail(w, 413, "Archive exceeds maximum upload size")
		return
	}

	var existing int

	err = a.Auth.DB.QueryRowContext(
		r.Context(),
		"SELECT COUNT(*) FROM mods WHERE game = ? AND slug = ?",
		game, slug,
	).Scan(&existing)

	if err != nil {
		fail(w, 500, "Database error")
		return
	}

	if existing != 0 {
		fail(w, 409, "A mod with this slug already exists")
		return
	}

	release, err := a.Storage.Reserve(size)
	if err != nil {
		fail(w, 503, err.Error())
		return
	}
	defer release()

	controller := http.NewResponseController(w)

	if err := controller.SetReadDeadline(
		time.Now().Add(2 * time.Hour),
	); err != nil {
		fail(w, 500, "Could not configure upload deadline")
		return
	}

	defer controller.SetReadDeadline(time.Time{})

	temp, err := os.CreateTemp(
		filepath.Join(a.Storage.DataDir, "uploads"),
		"upload-*.zip",
	)

	if err != nil {
		fail(w, 500, "Could not create upload file")
		return
	}

	tempPath := temp.Name()

	defer os.Remove(tempPath)
	defer temp.Close()

	r.Body = http.MaxBytesReader(w, r.Body, size)
	defer r.Body.Close()

	hash := sha256.New()

	written, err := io.CopyBuffer(
		io.MultiWriter(temp, hash),
		r.Body,
		make([]byte, 128*1024),
	)

	if err != nil || written != size {
		fail(w, 400, "Incomplete or failed upload")
		return
	}

	if err := temp.Sync(); err != nil {
		fail(w, 500, "Could not synchronize archive")
		return
	}

	if err := temp.Close(); err != nil {
		fail(w, 500, "Could not close archive")
		return
	}

	verifyCtx, cancel := context.WithTimeout(
		r.Context(), 10*time.Minute,
	)
	defer cancel()

	info, err := archive.VerifyZIP(verifyCtx, tempPath)

	if err != nil {
		log.Printf("Archive rejected: %v", err)
		fail(w, 422, "Archive failed security validation")
		return
	}

	checksum := hex.EncodeToString(hash.Sum(nil))

	storageName := filepath.Base(tempPath)
	finalPath := filepath.Join(
		a.Storage.DataDir, "mods", storageName,
	)

	tx, err := a.Auth.DB.BeginTx(r.Context(), nil)

	if err != nil {
		fail(w, 500, "Could not start database transaction")
		return
	}
	defer tx.Rollback()

	result, err := tx.ExecContext(
		r.Context(),
		`INSERT INTO mods
		(user_id, name, slug, description, game, category, status)
		VALUES (?, ?, ?, ?, ?, ?, 'pending')`,
		user.ID, name, slug, description, game, category,
	)

	if err != nil {
		log.Printf("Mod insert failed: %v", err)
		fail(w, 409, "Could not create mod record")
		return
	}

	modID, err := result.LastInsertId()

	if err != nil {
		fail(w, 500, "Could not retrieve mod ID")
		return
	}

	_, err = tx.ExecContext(
		r.Context(),
		`INSERT INTO mod_versions
		(mod_id, version, filename, storage_path,
		size_bytes, sha256, changelog, status)
		VALUES (?, ?, ?, ?, ?, ?, ?, 'pending')`,
		modID, version, slug+"-"+version+".zip",
		filepath.Join("mods", storageName),
		written, checksum, changelog,
	)

	if err != nil {
		fail(w, 500, "Could not create version record")
		return
	}

	if err := os.Link(tempPath, finalPath); err != nil {
		fail(w, 500, "Could not store archive")
		return
	}

	committed := false

	defer func() {
		if !committed {
			os.Remove(finalPath)
		}
	}()

	if err := tx.Commit(); err != nil {
		log.Printf("Upload commit failed: %v", err)
		fail(w, 500, "Could not commit submission")
		return
	}

	committed = true

	log.Printf(
		"Mod submitted: id=%d user=%d game=%s size=%d",
		modID, user.ID, game, written,
	)

	respond(w, 201, map[string]any{
		"status":         "pending",
		"mod_id":         modID,
		"name":           name,
		"version":        version,
		"size_bytes":     written,
		"sha256":         checksum,
		"files":          info.Files,
		"expanded_bytes": info.ExpandedBytes,
	})
}
