package api

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"gtmodmanager/server/internal/database"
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
	Pictures      int    `json:"pictures"`
	Revision      int64  `json:"revision"`
	Versions      int    `json:"versions"`
	MaxScreenshot int64  `json:"max_screenshot_bytes"`
	MaxPictures   int    `json:"max_pictures"`
}

// pictureChoice is one picture of an edited mod: one it has already, by number, or the next one sent, of this size.
type pictureChoice struct {
	Keep int   `json:"keep"`
	Size int64 `json:"size"`
}

type rowQuerier interface {
	QueryRow(query string, args ...any) *sql.Row
}

// loadOwnEdit reads one version of a mod userID uploaded, or sql.ErrNoRows.
func loadOwnEdit(q rowQuerier, versionID, userID int64) (ownEdit, error) {
	e := ownEdit{MaxScreenshot: maxScreenshotSize, MaxPictures: maxPictures}
	err := q.QueryRow(`
		SELECT v.id, m.id, m.name, m.slug, m.game, m.category, m.description,
		       v.version, v.changelog, COALESCE(p.license, ''), v.status, m.status, (SELECT COUNT(*) FROM version_pictures i WHERE i.version_id = v.id),
		       COALESCE((SELECT revision FROM mod_editor_state e WHERE e.mod_id = m.id), 0),
		       (SELECT COUNT(*) FROM mod_versions x WHERE x.mod_id = m.id)
		FROM mod_versions v JOIN mods m ON m.id = v.mod_id
		LEFT JOIN version_presentation p ON p.version_id = v.id
		WHERE v.id = ? AND m.user_id = ?
	`, versionID, userID).Scan(&e.ID, &e.ModID, &e.Name, &e.Slug, &e.Game, &e.Category, &e.Description,
		&e.Version, &e.Changelog, &e.License, &e.Status, &e.ModStatus, &e.Pictures, &e.Revision, &e.Versions)
	e.HasScreenshot = e.Pictures > 0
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
		SELECT p.path, p.size FROM version_pictures p
		JOIN mod_versions v ON v.id = p.version_id JOIN mods m ON m.id = v.mod_id
		WHERE v.id = ? AND m.user_id = ? AND p.position = ?
	`, id, user.ID, pictureNumber(r)).Scan(&key, &size)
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

// ownSave takes the fields as JSON, followed by the new pictures.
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
	if imageSize > maxPictures*maxScreenshotSize {
		fail(w, 413, "The pictures are too large")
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
		Name        string `json:"name"`
		Description string `json:"description"`
		Category    string `json:"category"`
		Version     string `json:"version"`
		Changelog   string `json:"changelog"`
		License     string `json:"license"`
		Revision    int64  `json:"revision"`
		// The pictures the version is to have, in order. Left out by older pages, which send at most one new picture
		// to replace the first, or ask to remove it.
		Pictures         *[]pictureChoice `json:"pictures"`
		RemoveScreenshot bool             `json:"remove_screenshot"`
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

	var newSizes []int64
	if req.Pictures == nil {
		if imageSize > 0 {
			newSizes = append(newSizes, imageSize)
		}
	} else {
		if len(*req.Pictures) > maxPictures {
			fail(w, 400, fmt.Sprintf("A mod can have at most %d pictures", maxPictures))
			return
		}
		kept := map[int]bool{}
		for _, choice := range *req.Pictures {
			if (choice.Keep > 0) == (choice.Size > 0) || choice.Keep < 0 || choice.Size < 0 || kept[choice.Keep] {
				fail(w, 400, "Invalid picture list")
				return
			}
			if choice.Keep > 0 {
				kept[choice.Keep] = true
			} else {
				newSizes = append(newSizes, choice.Size)
			}
		}
	}
	var total int64
	for _, size := range newSizes {
		if size > maxScreenshotSize {
			fail(w, 413, "The picture is too large")
			return
		}
		total += size
	}
	if total != imageSize {
		fail(w, 400, "Invalid picture list")
		return
	}

	var added []storedPicture
	committed := false
	if imageSize > 0 {
		release, err := a.Storage.ReserveWithAttachment(imageSize, int64(len(newSizes))*maxScreenshotSize)
		if err != nil {
			log.Printf("Picture reservation rejected: %v", err)
			fail(w, 503, "The server is busy with other uploads. Try again in a moment")
			return
		}
		defer release()
		added, err = stagePictures(body, newSizes, a.Storage.DataDir, func() error {
			http.NewResponseController(w).SetReadDeadline(time.Now().Add(2 * time.Minute))
			return nil
		})
		if err != nil {
			log.Printf("Screenshot processing failed: %v", err)
			fail(w, 422, "Could not process the picture. Use a JPEG or PNG within the size limits.")
			return
		}
		defer removeStaged(a.Storage.DataDir, added)
		undo, err := publishPictures(a.Storage.DataDir, added)
		defer func() {
			if !committed {
				undo()
			}
		}()
		if err == nil {
			// The files must be on disk before the database refers to them.
			err = syncFolder(filepath.Join(a.Storage.DataDir, "mods"))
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
	if !category || req.Category != before.Category && !database.CategoryInGame(req.Category, before.Game) {
		fail(w, 400, "Choose an active category")
		return
	}
	if taken {
		fail(w, 409, "This mod already has a version "+req.Version)
		return
	}

	current, err := versionPictures(r.Context(), tx, id)
	if err != nil {
		fail(w, 500, "Could not load the pictures")
		return
	}
	var pictures []storedPicture
	if req.Pictures != nil {
		next := added
		for _, choice := range *req.Pictures {
			switch {
			case choice.Size > 0:
				pictures, next = append(pictures, next[0]), next[1:]
			case choice.Keep <= len(current):
				pictures = append(pictures, current[choice.Keep-1])
			default:
				fail(w, 400, "Invalid picture list")
				return
			}
		}
	} else {
		pictures = append(pictures, added...)
		rest := current
		if len(rest) > 0 && (len(added) > 0 || req.RemoveScreenshot) {
			rest = rest[1:]
		}
		pictures = append(pictures, rest...)
	}
	pictureChanged := !slices.Equal(pictures, current)
	for _, step := range []struct {
		sql  string
		args []any
	}{
		{`INSERT INTO mod_editor_state(mod_id,revision) VALUES(?,1) ON CONFLICT(mod_id) DO UPDATE SET revision=revision+1`, []any{before.ModID}},
		{`UPDATE mods SET name=?,description=?,category=?,updated_at=CURRENT_TIMESTAMP WHERE id=?`, []any{req.Name, req.Description, req.Category, before.ModID}},
		{`UPDATE mod_versions SET version=?,changelog=? WHERE id=?`, []any{req.Version, req.Changelog, id}},
		{`INSERT INTO version_presentation(version_id,license) VALUES(?,?) ON CONFLICT(version_id) DO UPDATE SET license=excluded.license`, []any{id, req.License}},
	} {
		if _, err = tx.Exec(step.sql, step.args...); err != nil {
			log.Printf("Edit of version %d by user %d: %v", id, user.ID, err)
			fail(w, 500, "Could not save edit")
			return
		}
	}
	if pictureChanged {
		if err = saveVersionPictures(r.Context(), tx, id, pictures); err != nil {
			log.Printf("Edit pictures of version %d by user %d: %v", id, user.ID, err)
			fail(w, 500, "Could not save the pictures")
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
	for _, old := range current {
		if slices.Contains(pictures, old) {
			continue
		}
		if err := removeStoredFile(a.Storage.DataDir, old.key); err != nil {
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
