package api

import (
	"database/sql"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
)

// remove permanently deletes a mod with all its versions, archives and screenshots.
// The change history keeps its details. A deleted mod's slug can be used again.
func (a *CMSAPI) remove(w http.ResponseWriter, r *http.Request) {
	user := a.admin(w, r)
	if user == nil {
		return
	}
	var req struct {
		Name     string `json:"name"`
		Revision int64  `json:"revision"`
	}
	if !a.mutation(w, r, &req) {
		return
	}
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	before, err := loadCMSMod(a.Auth.DB, r, id)
	if errors.Is(err, sql.ErrNoRows) {
		fail(w, 404, "Mod not found")
		return
	}
	if err != nil {
		fail(w, 500, "Could not load mod")
		return
	}
	if req.Name != before.Name {
		fail(w, 400, "The title does not match. Type the mod's title exactly to delete it")
		return
	}
	deleteMod(w, r, a.Auth.DB, a.DataDir, user.ID, before, req.Revision)
}

// deleteMod removes a mod the caller has already allowed userID to delete, and
// writes the response.
func deleteMod(w http.ResponseWriter, r *http.Request, db *sql.DB, dataDir string, userID int64, before cmsMod, wantRevision int64) {
	id := before.ID
	tx, err := db.BeginTx(r.Context(), nil)
	if err != nil {
		fail(w, 500, "Could not start deletion")
		return
	}
	defer tx.Rollback()

	var revision int64
	var versions int
	err = tx.QueryRow(`SELECT COALESCE((SELECT revision FROM mod_editor_state WHERE mod_id=?),0),
		(SELECT COUNT(*) FROM mod_versions WHERE mod_id=?)`, id, id).Scan(&revision, &versions)
	if err != nil {
		fail(w, 500, "Could not check mod")
		return
	}
	if revision != wantRevision || versions != len(before.Versions) {
		fail(w, 409, "This mod was edited elsewhere. Reload before deleting")
		return
	}
	files, err := modFiles(tx, id)
	if err != nil {
		fail(w, 500, "Could not list the mod's files")
		return
	}
	const ofMod = ` WHERE version_id IN (SELECT id FROM mod_versions WHERE mod_id=?)`
	for _, statement := range []string{
		`DELETE FROM moderation_feedback` + ofMod,
		`DELETE FROM moderation_decisions` + ofMod,
		`DELETE FROM version_pcsx2` + ofMod,
		`DELETE FROM version_screenshots` + ofMod,
		`DELETE FROM version_presentation` + ofMod,
		`DELETE FROM mod_versions WHERE mod_id=?`,
		`DELETE FROM mod_editor_state WHERE mod_id=?`,
		`DELETE FROM mods WHERE id=?`,
	} {
		if _, err = tx.Exec(statement, id); err != nil {
			log.Printf("Delete mod %d: %v", id, err)
			fail(w, 500, "Could not delete mod")
			return
		}
	}
	if err = audit(tx, userID, "mod", strconv.FormatInt(id, 10), before, map[string]bool{"deleted": true}); err == nil {
		err = tx.Commit()
	}
	if err != nil {
		fail(w, 500, "Could not save deletion")
		return
	}
	// The mod is gone once committed. A file left behind here is moved to
	// quarantine by the storage check at the next server start.
	for _, key := range files {
		if err := removeStoredFile(dataDir, key); err != nil {
			log.Printf("Remove file of deleted mod %d: %v", id, err)
		}
	}
	respond(w, 200, map[string]any{"id": id, "deleted": true})
}

func modFiles(tx *sql.Tx, id int64) ([]string, error) {
	rows, err := tx.Query(`SELECT storage_path FROM mod_versions WHERE mod_id=?
		UNION ALL SELECT p.path FROM version_pictures p
		JOIN mod_versions v ON v.id=p.version_id WHERE v.mod_id=?`, id, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var files []string
	for rows.Next() {
		var key string
		if err := rows.Scan(&key); err != nil {
			return nil, err
		}
		files = append(files, key)
	}
	return files, rows.Err()
}

func removeStoredFile(dataDir, key string) error {
	name := filepath.Base(key)
	if key != filepath.Join("mods", name) || name == "." || name == ".." {
		return fmt.Errorf("invalid storage path %q", key)
	}
	root, err := os.OpenRoot(filepath.Join(dataDir, "mods"))
	if err != nil {
		return err
	}
	defer root.Close()
	// An archive kept in R2 is not here: RemoveDeletedRemotes sees to it.
	if err := root.Remove(name); !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}
