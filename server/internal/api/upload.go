package api

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"gtmodmanager/server/internal/database"
	"hash"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"

	"gtmodmanager/server/internal/archive"
	"gtmodmanager/server/internal/pcsx2"
	"gtmodmanager/server/internal/storage"
)

type UploadAPI struct {
	Auth    *AuthAPI
	Storage *storage.Manager
	// AutoApprove holds lowercase usernames whose uploads are published
	// without waiting for moderation.
	AutoApprove map[string]bool
}

// ParseUsernameList turns a comma-separated list of usernames into a
// case-insensitive set.
func ParseUsernameList(list string) map[string]bool {
	names := map[string]bool{}
	for _, name := range strings.Split(list, ",") {
		if name = strings.TrimSpace(name); name != "" {
			names[strings.ToLower(name)] = true
		}
	}
	return names
}

var uploadSlugPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{1,79}$`)
var uploadVersionPattern = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._-]{0,39}$`)

const uploadContentType = "application/vnd.gtmods.upload"
const maxUploadMetadata = 80 * 1024

type uploadMetadata struct {
	Name          string
	Slug          string
	Game          string
	Category      string
	Version       string
	Description   string
	Changelog     string
	License       string
	PackageFormat string
}

func (a *UploadAPI) RegisterRoutes(mux *http.ServeMux) {
	mux.HandleFunc("POST /api/v1/mods/upload", a.Upload)
	mux.HandleFunc("POST /api/v1/mods/{id}/versions", a.Upload)
	mux.HandleFunc("GET /api/v1/me/submissions/{id}", a.ownDetail)
	mux.HandleFunc("PUT /api/v1/me/submissions/{id}", a.ownSave)
	mux.HandleFunc("GET /api/v1/me/submissions/{id}/screenshot", a.ownScreenshot)
	mux.HandleFunc("DELETE /api/v1/me/mods/{id}", a.ownDelete)
	mux.HandleFunc("GET /api/v1/mods/upload", func(w http.ResponseWriter, r *http.Request) {
		respond(w, http.StatusOK, map[string]int64{"max_archive_bytes": a.Storage.MaxUpload, "max_screenshot_bytes": maxScreenshotSize, "max_screenshots": maxPictures})
	})
}

func (a *UploadAPI) Upload(w http.ResponseWriter, r *http.Request) {
	if !a.Auth.validOrigin(r) ||
		r.Header.Get("X-GTMods-Upload") != "1" {
		fail(w, 403, "Invalid request origin")
		return
	}

	user := a.Auth.requireSession(w, r)
	if user == nil {
		return
	}

	var modID int64
	if raw := r.PathValue("id"); raw != "" {
		id, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || id < 1 {
			fail(w, 404, "Mod not found")
			return
		}
		modID = id
	}

	if user.Role != "admin" && user.Role != "contributor" {
		fail(w, 403, "Upload permission denied")
		return
	}

	if r.Header.Get("Content-Type") != uploadContentType {
		fail(w, 415, "Unsupported upload content type")
		return
	}

	if r.ContentLength <= 0 {
		fail(w, 411, "Content-Length is required")
		return
	}
	metadataSize, err := strconv.ParseInt(r.Header.Get("X-GTMods-Metadata-Length"), 10, 64)
	if err != nil || metadataSize <= 0 || metadataSize > maxUploadMetadata || metadataSize >= r.ContentLength {
		fail(w, 400, "Invalid upload metadata length")
		return
	}
	var screenshotSize int64 // of all pictures together
	var pictureSizes []int64
	if raw := r.Header.Get("X-GTMods-Screenshot-Length"); raw != "" {
		lengths := strings.Split(raw, ",") // one for each picture, in order
		if len(lengths) > maxPictures {
			fail(w, 400, fmt.Sprintf("Upload at most %d pictures", maxPictures))
			return
		}
		for _, length := range lengths {
			n, err := strconv.ParseInt(strings.TrimSpace(length), 10, 64)
			if err != nil || n < 1 || n > maxScreenshotSize {
				fail(w, 400, "Invalid screenshot length")
				return
			}
			pictureSizes = append(pictureSizes, n)
			screenshotSize += n
		}
		if screenshotSize >= r.ContentLength-metadataSize {
			fail(w, 400, "Invalid screenshot length")
			return
		}
	}
	size := r.ContentLength - metadataSize - screenshotSize
	if size > a.Storage.MaxUpload {
		fail(w, 413, "Archive exceeds maximum upload size")
		return
	}

	release, err := a.Storage.ReserveWithAttachment(size, int64(len(pictureSizes))*maxScreenshotSize)
	if err != nil {
		log.Printf("Upload reservation rejected: %v", err)
		fail(w, 503, "Upload capacity unavailable")
		return
	}
	defer release()

	controller := http.NewResponseController(w)

	if err := controller.SetReadDeadline(
		time.Now().Add(30 * time.Second),
	); err != nil {
		fail(w, 500, "Could not configure upload deadline")
		return
	}

	r.Body = http.MaxBytesReader(w, r.Body, r.ContentLength)
	decoder := json.NewDecoder(io.LimitReader(r.Body, metadataSize))
	decoder.DisallowUnknownFields()
	var metadata uploadMetadata
	if err := decoder.Decode(&metadata); err != nil || decoder.Decode(new(any)) != io.EOF {
		fail(w, 400, "Invalid mod metadata")
		return
	}

	name := strings.TrimSpace(metadata.Name)
	slug := strings.TrimSpace(metadata.Slug)
	game := metadata.Game
	category := metadata.Category
	version := strings.TrimSpace(metadata.Version)
	description := strings.TrimSpace(metadata.Description)
	changelog := strings.TrimSpace(metadata.Changelog)
	license := strings.TrimSpace(metadata.License)
	format := metadata.PackageFormat
	if format != "" && format != "native" && format != pcsx2.Format {
		fail(w, 400, "Unsupported package format")
		return
	}
	if len(license) > 160 || strings.IndexFunc(license, unicode.IsControl) >= 0 {
		fail(w, 400, "Invalid license")
		return
	}

	if !uploadVersionPattern.MatchString(version) || len(changelog) > 4000 {
		fail(w, 400, "Invalid version or changelog")
		return
	}

	if modID == 0 {
		if len(name) < 2 || len(name) > 120 || !uploadSlugPattern.MatchString(slug) || len(description) > 8000 {
			fail(w, 400, "Invalid mod metadata")
			return
		}
		if !database.ValidGame(game) {
			fail(w, 400, "Unsupported game")
			return
		}
		valid, categoryErr := database.ValidCategory(r.Context(), a.Auth.DB, game, category)
		if categoryErr != nil {
			fail(w, 500, "Could not load categories")
			return
		}
		if !valid {
			fail(w, 400, "That category is not one of this game's")
			return
		}

		var existing bool
		err = a.Auth.DB.QueryRowContext(r.Context(),
			"SELECT EXISTS(SELECT 1 FROM mods WHERE game = ? AND slug = ?)",
			game, slug).Scan(&existing)
		if err != nil {
			fail(w, 500, "Database error")
			return
		}
		if existing {
			fail(w, 409, "A mod with this slug already exists")
			return
		}
	} else {
		if name != "" || slug != "" || game != "" || category != "" || description != "" {
			fail(w, 400, "Mod name, slug, game, category and description are set on the original submission")
			return
		}
		var existing bool
		err = a.Auth.DB.QueryRowContext(r.Context(), `
			SELECT name, slug, game, category, EXISTS (
				SELECT 1 FROM mod_versions WHERE mod_id = mods.id AND version = ?
			)
			FROM mods WHERE id = ? AND user_id = ?
		`, version, modID, user.ID).Scan(&name, &slug, &game, &category, &existing)
		if errors.Is(err, sql.ErrNoRows) {
			fail(w, 404, "Mod not found")
			return
		}
		if err != nil {
			fail(w, 500, "Database error")
			return
		}
		if existing {
			fail(w, 409, "This version already exists")
			return
		}
	}

	if format == pcsx2.Format && game == database.GameTT {
		fail(w, 400, "Tourist Trophy: R-Spec reads PCSX2 texture packs itself. Upload the pack as a native mod ZIP")
		return
	}

	uploadDir := filepath.Join(a.Storage.DataDir, "uploads")
	pictures, err := stagePictures(r.Body, pictureSizes, a.Storage.DataDir, func() error {
		return controller.SetReadDeadline(time.Now().Add(time.Minute))
	})
	if err != nil {
		log.Printf("Screenshot processing failed: %v", err)
		fail(w, 422, "Could not process screenshot. Use a JPEG or PNG within the size limits.")
		return
	}
	defer removeStaged(a.Storage.DataDir, pictures)

	if err := controller.SetReadDeadline(time.Now().Add(2 * time.Hour)); err != nil {
		fail(w, 500, "Could not configure transfer deadline")
		return
	}

	temp, err := os.CreateTemp(
		uploadDir,
		"upload-*.zip",
	)

	if err != nil {
		fail(w, 500, "Could not create upload file")
		return
	}

	tempPath := temp.Name()

	defer os.Remove(tempPath)
	defer temp.Close()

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

	controller.SetReadDeadline(time.Time{})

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

	normalized, err := archive.NormalizeZIP(verifyCtx, tempPath)
	var info archive.ZipInfo
	if err == nil {
		info, err = archive.VerifyZIP(verifyCtx, tempPath)
	}

	if err != nil {
		log.Printf("Archive rejected: user=%s game=%s size=%d: %v",
			user.Username, game, size, err)
		if rejection, ok := archive.AsRejection(err); ok {
			fail(w, 422, "Archive failed security validation: "+rejection.Error())
		} else {
			fail(w, 422, "Archive failed security validation")
		}
		return
	}

	if normalized {
		// The archive was rewritten with "/" separators, so the stored
		// size and checksum must describe the new file.
		written, hash, err = hashFile(tempPath)
		if err != nil {
			fail(w, 500, "Could not read normalized archive")
			return
		}
		log.Printf("Archive normalized: user=%s game=%s size=%d->%d",
			user.Username, game, size, written)
	}

	var pack pcsx2.Pack
	if format == pcsx2.Format {
		pack, err = pcsx2.InspectZIP(tempPath)
		if err != nil {
			fail(w, 422, err.Error())
			return
		}
	}

	checksum := hex.EncodeToString(hash.Sum(nil))

	storageName := filepath.Base(tempPath)
	finalPath := filepath.Join(
		a.Storage.DataDir, "mods", storageName,
	)

	status := "pending"
	if a.AutoApprove[strings.ToLower(user.Username)] {
		status = "approved"
	}

	tx, err := a.Auth.DB.BeginTx(r.Context(), nil)

	if err != nil {
		fail(w, 500, "Could not start database transaction")
		return
	}
	defer tx.Rollback()

	if modID == 0 {
		err = tx.QueryRowContext(r.Context(), `
			INSERT INTO mods (user_id, name, slug, description, game, category, status)
			VALUES (?, ?, ?, ?, ?, ?, ?)
			ON CONFLICT(game, slug) DO NOTHING
			RETURNING id
		`, user.ID, name, slug, description, game, category, status).Scan(&modID)
		if errors.Is(err, sql.ErrNoRows) {
			fail(w, 409, "A mod with this slug already exists")
			return
		}
	} else {
		// Check ownership again inside the transaction. An approved mod
		// stays public while its new version awaits a decision. An
		// auto-approved version publishes the mod right away.
		err = tx.QueryRowContext(r.Context(), `
			UPDATE mods SET status = CASE
				WHEN ? = 'approved' THEN 'approved'
				WHEN status = 'rejected' THEN 'pending'
				ELSE status END
			WHERE id = ? AND user_id = ?
			RETURNING name, slug, game
		`, status, modID, user.ID).Scan(&name, &slug, &game)
		if errors.Is(err, sql.ErrNoRows) {
			fail(w, 404, "Mod not found")
			return
		}
	}
	if err != nil {
		log.Printf("Upload mod write failed: %v", err)
		fail(w, 500, "Could not save mod record")
		return
	}

	var versionID int64
	err = tx.QueryRowContext(r.Context(), `
		INSERT INTO mod_versions (mod_id, version, filename, storage_path, size_bytes, sha256, changelog, status)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(mod_id, version) DO NOTHING
		RETURNING id
	`, modID, version, slug+"-"+version+".zip", filepath.Join("mods", storageName),
		written, checksum, changelog, status).Scan(&versionID)
	if errors.Is(err, sql.ErrNoRows) {
		fail(w, 409, "This version already exists")
		return
	}
	if err != nil {
		log.Printf("Upload version write failed: %v", err)
		fail(w, 500, "Could not save version record")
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

	if format == pcsx2.Format {
		if _, err := tx.ExecContext(r.Context(),
			"INSERT INTO version_pcsx2 (version_id, includes_dumps) VALUES (?, ?)", versionID, pack.IncludesDumps); err != nil {
			log.Printf("Could not save PCSX2 pack metadata: %v", err)
			fail(w, 500, "Could not save package format")
			return
		}
	}

	if license != "" || len(pictures) > 0 {
		undo, err := publishPictures(a.Storage.DataDir, pictures)
		defer func() {
			if !committed {
				undo()
			}
		}()
		if err != nil {
			fail(w, 500, "Could not store screenshot")
			return
		}
		_, err = tx.ExecContext(r.Context(), `INSERT INTO version_presentation (version_id, license) VALUES (?, ?)`, versionID, license)
		if err == nil {
			err = saveVersionPictures(r.Context(), tx, versionID, pictures)
		}
		if err != nil {
			log.Printf("Could not save version presentation: %v", err)
			fail(w, 500, "Could not save license or screenshot")
			return
		}
	}

	// Persist the directory entry before committing the database reference.
	directory, err := os.Open(filepath.Dir(finalPath))
	if err != nil {
		fail(w, 500, "Could not open archive directory")
		return
	}
	err = directory.Sync()
	closeErr := directory.Close()
	if err != nil || closeErr != nil {
		fail(w, 500, "Could not synchronize archive directory")
		return
	}

	var superseded []string
	if status == "approved" {
		if superseded, err = pruneOldCarVersions(r.Context(), tx, modID); err != nil {
			log.Printf("Upload could not remove old versions of mod %d: %v", modID, err)
			fail(w, 500, "Could not replace the older versions")
			return
		}
	}

	if err := tx.Commit(); err != nil {
		log.Printf("Upload commit failed: %v", err)
		fail(w, 500, "Could not commit submission")
		return
	}

	committed = true
	removePrunedFiles(a.Storage.DataDir, modID, superseded)

	log.Printf(
		"Mod submitted: id=%d version=%d user=%d game=%s size=%d status=%s",
		modID, versionID, user.ID, game, written, status,
	)

	respond(w, 201, map[string]any{
		"status":         status,
		"mod_id":         modID,
		"version_id":     versionID,
		"name":           name,
		"version":        version,
		"size_bytes":     written,
		"sha256":         checksum,
		"files":          info.Files,
		"expanded_bytes": info.ExpandedBytes,
	})
}

func hashFile(filename string) (int64, hash.Hash, error) {
	file, err := os.Open(filename)
	if err != nil {
		return 0, nil, err
	}
	defer file.Close()
	sum := sha256.New()
	n, err := io.Copy(sum, file)
	return n, sum, err
}
