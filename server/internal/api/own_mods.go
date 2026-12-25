package api

import (
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// Uploaders edit and delete their own mods here. The archive, game and slug stay
// as uploaded: installed copies and links to the mod's page depend on them.
// Whether a mod is private is the administrator's choice, so it is not editable.

type ownEdit struct {
	ID            int64  `json:"id"`
	ModID         int64  `json:"mod_id"`
	Name          string `json:"name"`
	Slug          string `json:"slug"`
	Game          string `json:"game"`
	Category      string `json:"category"`
	Description   string `json:"description"`
	Version       string `json:"version"`
	Changelog     string `json:"changelog"`
	License       string `json:"license"`
	Status        string `json:"status"`
	ModStatus     string `json:"mod_status"`
	HasScreenshot bool   `json:"has_screenshot"`
	Revision      int64  `json:"revision"`
	Versions      int    `json:"versions"`
	MaxScreenshot int64  `json:"max_screenshot_bytes"`
	screenshot    sql.NullString
}

type rowQuerier interface {
	QueryRow(query string, args ...any) *sql.Row
}

// loadOwnEdit reads one version of a mod userID uploaded, or sql.ErrNoRows.
func loadOwnEdit(q rowQuerier, versionID, userID int64) (ownEdit, error) {
	e := ownEdit{MaxScreenshot: maxScreenshotSize}
	err := q.QueryRow(`
		SELECT v.id, m.id, m.name, m.slug, m.game, m.category, m.description,
		       v.version, v.changelog, COALESCE(p.license, ''), v.status, m.status, p.screenshot_path,
		       COALESCE((SELECT revision FROM mod_editor_state e WHERE e.mod_id = m.id), 0),
		       (SELECT COUNT(*) FROM mod_versions x WHERE x.mod_id = m.id)
		FROM mod_versions v JOIN mods m ON m.id = v.mod_id
		LEFT JOIN version_presentation p ON p.version_id = v.id
		WHERE v.id = ? AND m.user_id = ?
	`, versionID, userID).Scan(&e.ID, &e.ModID, &e.Name, &e.Slug, &e.Game, &e.Category, &e.Description,
		&e.Version, &e.Changelog, &e.License, &e.Status, &e.ModStatus, &e.screenshot, &e.Revision, &e.Versions)
	e.HasScreenshot = e.screenshot.Valid
	return e, err
}

func (a *UploadAPI) ownDetail(w http.ResponseWriter, r *http.Request) {
	user := a.Auth.requireSession(w, r)
	if user == nil {
		return
	}
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	entry, err := loadOwnEdit(a.Auth.DB, id, user.ID)
	if errors.Is(err, sql.ErrNoRows) {
		fail(w, 404, "Submission not found")
		return
	}
	if err != nil {
		fail(w, 500, "Could not load submission")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	respond(w, 200, entry)
}

// ownScreenshot shows the uploader their picture, whatever the review status.
func (a *UploadAPI) ownScreenshot(w http.ResponseWriter, r *http.Request) {
	user := a.Auth.requireSession(w, r)
	if user == nil {
		return
	}
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	var key string
	var size int64
	err := a.Auth.DB.QueryRowContext(r.Context(), `
		SELECT p.screenshot_path, p.screenshot_size FROM version_presentation p
		JOIN mod_versions v ON v.id = p.version_id JOIN mods m ON m.id = v.mod_id
		WHERE v.id = ? AND m.user_id = ? AND p.screenshot_path IS NOT NULL
	`, id, user.ID).Scan(&key, &size)
	if errors.Is(err, sql.ErrNoRows) {
		http.NotFound(w, r)
		return
	}
	if err != nil {
		fail(w, 500, "Unable to look up screenshot")
		return
	}
	file, err := openStoredArchive(a.Storage.DataDir, key, size)
	if err != nil {
		log.Printf("Open screenshot %d: %v", id, err)
		fail(w, 503, "Screenshot unavailable")
		return
	}
	defer file.Close()
	w.Header().Set("Content-Type", "image/jpeg")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "no-store")
	http.ServeContent(w, r, "screenshot.jpg", time.Time{}, file)
}

// ownRequest checks that a change comes from this website.
func (a *UploadAPI) ownRequest(w http.ResponseWriter, r *http.Request) bool {
	if !a.Auth.validOrigin(r) || r.Header.Get("X-GTMods-Edit") != "1" {
		fail(w, 403, "Invalid request origin")
		return false
	}
	return true
}

// ownSave takes the fields as JSON, followed by a new picture if there is one.
func (a *UploadAPI) ownSave(w http.ResponseWriter, r *http.Request) {
	if !a.ownRequest(w, r) {
		return
	}
	user := a.Auth.requireSession(w, r)
	if user == nil {
		return
	}
	if r.Header.Get("Content-Type") != uploadContentType {
		fail(w, 415, "Unsupported edit content type")
		return
	}
	metadataSize, err := strconv.ParseInt(r.Header.Get("X-GTMods-Metadata-Length"), 10, 64)
	if err != nil || metadataSize <= 0 || metadataSize > maxUploadMetadata || r.ContentLength < metadataSize {
		fail(w, 400, "Invalid edit length")
		return
	}
	imageSize := r.ContentLength - metadataSize
	if imageSize > maxScreenshotSize {
		fail(w, 413, "The picture is too large")
		return
	}
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if _, err = loadOwnEdit(a.Auth.DB, id, user.ID); errors.Is(err, sql.ErrNoRows) {
		fail(w, 404, "Submission not found")
		return
	} else if err != nil {
		fail(w, 500, "Could not load submission")
		return
	}

	// Recorders in tests have no connection deadline to set.
	http.NewResponseController(w).SetReadDeadline(time.Now().Add(2 * time.Minute))
	body := http.MaxBytesReader(w, r.Body, r.ContentLength)
	decoder := json.NewDecoder(io.LimitReader(body, metadataSize))
	decoder.DisallowUnknownFields()
	var req struct {
		Name             string `json:"name"`
		Description      string `json:"description"`
		Category         string `json:"category"`
		Version          string `json:"version"`
		Changelog        string `json:"changelog"`
		License          string `json:"license"`
		Revision         int64  `json:"revision"`
		RemoveScreenshot bool   `json:"remove_screenshot"`
	}
	if decoder.Decode(&req) != nil || decoder.Decode(new(any)) != io.EOF {
		fail(w, 400, "Invalid edit")
		return
	}
	req.Name, req.Version = strings.TrimSpace(req.Name), strings.TrimSpace(req.Version)
	req.Description, req.Changelog = strings.TrimSpace(req.Description), strings.TrimSpace(req.Changelog)
	req.License = strings.TrimSpace(req.License)
	if len(req.Name) < 2 || !validText(req.Name, 120, false) || !validText(req.Description, 8000, true) ||
		!uploadVersionPattern.MatchString(req.Version) || !validText(req.Changelog, 4000, true) || !validText(req.License, 160, false) {
		fail(w, 400, "Check the name, version and text lengths")
		return
	}

	var newKey string
	var newSize int64
	committed := false
	if imageSize > 0 {
		release, err := a.Storage.ReserveWithAttachment(imageSize, maxScreenshotSize)
		if err != nil {
			log.Printf("Picture reservation rejected: %v", err)
			fail(w, 503, "The server is busy with other uploads. Try again in a moment")
			return
		}
		defer release()
		temp, size, err := stageScreenshot(body, imageSize, filepath.Join(a.Storage.DataDir, "uploads"))
		if err != nil {
			log.Printf("Screenshot processing failed: %v", err)
			fail(w, 422, "Could not process the picture. Use a JPEG or PNG within the size limits.")
			return
		}
		defer os.Remove(temp)
		newKey, newSize = filepath.Join("mods", filepath.Base(temp)), size
		stored := filepath.Join(a.Storage.DataDir, newKey)
		if err := os.Link(temp, stored); err != nil {
			fail(w, 500, "Could not store the picture")
			return
		}
		defer func() {
			if !committed {
				os.Remove(stored)
			}
		}()
		// The file must be on disk before the database refers to it.
		directory, err := os.Open(filepath.Dir(stored))
		if err == nil {
			err = directory.Sync()
			directory.Close()
		}
		if err != nil {
			fail(w, 500, "Could not store the picture")
			return
		}
	}

	tx, err := a.Auth.DB.BeginTx(r.Context(), nil)
	if err != nil {
		fail(w, 500, "Could not start edit")
		return
	}
	defer tx.Rollback()
	before, err := loadOwnEdit(tx, id, user.ID)
	if errors.Is(err, sql.ErrNoRows) {
		fail(w, 404, "Submission not found")
		return
	}
	if err != nil {
		fail(w, 500, "Could not load submission")
		return
	}
	if before.Revision != req.Revision {
		fail(w, 409, "This mod was edited elsewhere. Close this and open Edit again")
		return
	}
	var category, taken bool
	err = tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM mod_categories WHERE slug=? AND (active=1 OR slug=?)),
		EXISTS(SELECT 1 FROM mod_versions WHERE mod_id=? AND version=? AND id<>?)`,
		req.Category, before.Category, before.ModID, req.Version, id).Scan(&category, &taken)
	if err != nil {
		fail(w, 500, "Could not check edit")
		return
	}
	if !category {
		fail(w, 400, "Choose an active category")
		return
	}
	if taken {
		fail(w, 409, "This mod already has a version "+req.Version)
		return
	}

	var picture any
	pictureChanged := newKey != "" || (req.RemoveScreenshot && before.HasScreenshot)
	if newKey != "" {
		picture = newKey
	}
	for _, step := range []struct {
		run  bool
		sql  string
		args []any
	}{
		{true, `INSERT INTO mod_editor_state(mod_id,revision) VALUES(?,1) ON CONFLICT(mod_id) DO UPDATE SET revision=revision+1`, []any{before.ModID}},
		{true, `UPDATE mods SET name=?,description=?,category=?,updated_at=CURRENT_TIMESTAMP WHERE id=?`, []any{req.Name, req.Description, req.Category, before.ModID}},
		{true, `UPDATE mod_versions SET version=?,changelog=? WHERE id=?`, []any{req.Version, req.Changelog, id}},
		{true, `INSERT INTO version_presentation(version_id,license) VALUES(?,?) ON CONFLICT(version_id) DO UPDATE SET license=excluded.license`, []any{id, req.License}},
		{pictureChanged, `UPDATE version_presentation SET screenshot_path=?,screenshot_size=? WHERE version_id=?`, []any{picture, newSize, id}},
	} {
		if !step.run {
			continue
		}
		if _, err = tx.Exec(step.sql, step.args...); err != nil {
			log.Printf("Edit of version %d by user %d: %v", id, user.ID, err)
			fail(w, 500, "Could not save edit")
			return
		}
	}
	after, err := loadOwnEdit(tx, id, user.ID)
	if err == nil {
		err = audit(tx, user.ID, "mod", strconv.FormatInt(before.ModID, 10), before, struct {
			ownEdit
			PictureChanged bool `json:"picture_changed"`
		}{after, pictureChanged})
	}
	if err == nil {
		err = tx.Commit()
	}
	if err != nil {
		log.Printf("Edit of version %d by user %d: %v", id, user.ID, err)
		fail(w, 500, "Could not save edit")
		return
	}
	committed = true
	if pictureChanged && before.HasScreenshot {
		if err := removeStoredFile(a.Storage.DataDir, before.screenshot.String); err != nil {
			log.Printf("Remove replaced picture of version %d: %v", id, err)
		}
	}
	respond(w, 200, after)
}

func (a *UploadAPI) ownDelete(w http.ResponseWriter, r *http.Request) {
	if !a.ownRequest(w, r) {
		return
	}
	user := a.Auth.requireSession(w, r)
	if user == nil {
		return
	}
	var req struct {
		Name     string `json:"name"`
		Revision int64  `json:"revision"`
		Versions int    `json:"versions"`
	}
	if r.Header.Get("Content-Type") != "application/json" ||
		json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&req) != nil {
		fail(w, 400, "Invalid request")
		return
	}
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	var owned bool
	if err := a.Auth.DB.QueryRowContext(r.Context(),
		`SELECT EXISTS(SELECT 1 FROM mods WHERE id=? AND user_id=?)`, id, user.ID).Scan(&owned); err != nil {
		fail(w, 500, "Could not load mod")
		return
	}
	if !owned {
		fail(w, 404, "Mod not found")
		return
	}
	before, err := loadCMSMod(a.Auth.DB, r, id)
	if err != nil {
		fail(w, 500, "Could not load mod")
		return
	}
	if req.Name != before.Name || req.Versions != len(before.Versions) {
		fail(w, 409, "This mod was changed elsewhere. Close this and try again")
		return
	}
	deleteMod(w, r, a.Auth.DB, a.Storage.DataDir, user.ID, before, req.Revision)
}
