package api

import (
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"strconv"
	"strings"
	"unicode"

	"gtmodmanager/server/internal/database"
)

type ModerationAPI struct {
	Auth      *AuthAPI
	Downloads *DownloadAPI
}

type pendingVersion struct {
	ID            int64  `json:"id"`
	Name          string `json:"name"`
	Username      string `json:"username"`
	Version       string `json:"version"`
	Game          string `json:"game"`
	Category      string `json:"category"`
	Description   string `json:"description"`
	Changelog     string `json:"changelog"`
	Size          int64  `json:"size_bytes"`
	License       string `json:"license"`
	PCSX2         bool   `json:"pcsx2"`
	IncludesDumps bool   `json:"includes_dumps"`
	HasScreenshot bool   `json:"has_screenshot"`
	SHA256        string `json:"sha256"`
}

func (a *ModerationAPI) RegisterRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/v1/admin/submissions", a.list)
	mux.HandleFunc("GET /api/v1/admin/submissions/{id}/download", a.download)
	mux.HandleFunc("GET /api/v1/admin/submissions/{id}/screenshot", func(w http.ResponseWriter, r *http.Request) {
		if a.requireAdmin(w, r) != nil {
			a.Downloads.screenshot(w, r, true)
		}
	})
	mux.HandleFunc("POST /api/v1/admin/submissions/{id}/decision", a.decide)
}

func (a *ModerationAPI) requireAdmin(w http.ResponseWriter, r *http.Request) *database.User {
	user := a.Auth.requireSession(w, r)
	if user == nil {
		return nil
	}
	if !user.CanModerate() {
		fail(w, 403, "Moderator access required")
		return nil
	}
	return user
}

func (a *ModerationAPI) list(w http.ResponseWriter, r *http.Request) {
	if a.requireAdmin(w, r) == nil {
		return
	}
	var after int64
	if raw := r.URL.Query().Get("after"); raw != "" {
		value, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || value < 0 {
			fail(w, 400, "Invalid submission cursor")
			return
		}
		after = value
	}

	const pageSize = 25
	rows, err := a.Auth.DB.QueryContext(r.Context(), `
		SELECT v.id, m.name, u.username, v.version, m.game, m.category,
		       m.description, v.changelog, v.size_bytes, v.sha256,
		       COALESCE(p.license, ''), p.screenshot_path IS NOT NULL,
		       x.version_id IS NOT NULL, COALESCE(x.includes_dumps, 0)
		FROM mod_versions v
		JOIN mods m ON m.id = v.mod_id
		JOIN users u ON u.id = m.user_id
		LEFT JOIN version_presentation p ON p.version_id = v.id
		LEFT JOIN version_pcsx2 x ON x.version_id = v.id
		WHERE v.status = 'pending' AND v.id > ?
		ORDER BY v.id LIMIT ?
	`, after, pageSize+1)
	if err != nil {
		fail(w, 500, "Could not load submissions")
		return
	}
	defer rows.Close()

	entries := make([]pendingVersion, 0, pageSize+1)
	for rows.Next() {
		var v pendingVersion
		err := rows.Scan(&v.ID, &v.Name, &v.Username, &v.Version, &v.Game, &v.Category,
			&v.Description, &v.Changelog, &v.Size, &v.SHA256, &v.License, &v.HasScreenshot, &v.PCSX2, &v.IncludesDumps)
		if err != nil {
			fail(w, 500, "Could not load submissions")
			return
		}
		entries = append(entries, v)
	}
	if rows.Err() != nil {
		fail(w, 500, "Could not load submissions")
		return
	}
	var next int64
	if len(entries) > pageSize {
		entries = entries[:pageSize]
		next = entries[len(entries)-1].ID
	}
	respond(w, 200, map[string]any{"submissions": entries, "next": next})
}

func (a *ModerationAPI) download(w http.ResponseWriter, r *http.Request) {
	if a.requireAdmin(w, r) == nil {
		return
	}
	a.Downloads.serve(w, r, true)
}

func (a *ModerationAPI) decide(w http.ResponseWriter, r *http.Request) {
	user := a.requireAdmin(w, r)
	if user == nil {
		return
	}
	if a.Auth.PublicURL == "" || r.Header.Get("Origin") != a.Auth.PublicURL ||
		r.Header.Get("X-GTMods-Moderation") != "1" {
		fail(w, 403, "Invalid request origin")
		return
	}

	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id < 1 {
		fail(w, 404, "Submission not found")
		return
	}
	var request struct {
		Decision string `json:"decision"`
		Reason   string `json:"reason"`
	}
	if r.Header.Get("Content-Type") != "application/json" {
		fail(w, 415, "Content-Type must be application/json")
		return
	}
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&request) != nil || decoder.Decode(new(any)) != io.EOF ||
		(request.Decision != "approved" && request.Decision != "rejected") {
		fail(w, 400, "Invalid moderation decision")
		return
	}

	reason := strings.TrimSpace(request.Reason)
	if len(reason) > 512 || (reason != "" && request.Decision != "rejected") ||
		strings.IndexFunc(reason, func(ch rune) bool {
			return unicode.IsControl(ch) && ch != '\n' && ch != '\t'
		}) >= 0 {
		fail(w, 400, "Invalid rejection reason")
		return
	}

	ctx := r.Context()
	tx, err := a.Auth.DB.BeginTx(ctx, nil)
	if err != nil {
		fail(w, 500, "Could not start moderation")
		return
	}
	defer tx.Rollback()

	var modID, size int64
	var key string
	err = tx.QueryRowContext(ctx, `
		UPDATE mod_versions SET status = ?
		WHERE id = ? AND status = 'pending'
		RETURNING mod_id, storage_path, size_bytes
	`, request.Decision, id).Scan(&modID, &key, &size)
	if errors.Is(err, sql.ErrNoRows) {
		fail(w, 409, "Submission is no longer pending")
		return
	}
	if err != nil {
		log.Printf("Moderation update failed for version %d: %v", id, err)
		fail(w, 500, "Could not update submission")
		return
	}
	if request.Decision == "approved" {
		file, err := openStoredArchive(a.Downloads.DataDir, key, size)
		if err != nil {
			log.Printf("Moderation archive unavailable for version %d: %v", id, err)
			fail(w, 409, "Archive unavailable for approval")
			return
		}
		file.Close()
		err = tx.QueryRowContext(ctx, `
			SELECT screenshot_path, screenshot_size FROM version_presentation
			WHERE version_id = ? AND screenshot_path IS NOT NULL
		`, id).Scan(&key, &size)
		if err == nil {
			file, err = openStoredArchive(a.Downloads.DataDir, key, size)
			if err != nil {
				log.Printf("Moderation screenshot unavailable for version %d: %v", id, err)
				fail(w, 409, "Screenshot unavailable for approval")
				return
			}
			file.Close()
		} else if !errors.Is(err, sql.ErrNoRows) {
			fail(w, 500, "Could not check screenshot")
			return
		}
	}

	_, err = tx.ExecContext(ctx, `
		UPDATE mods SET updated_at = CURRENT_TIMESTAMP, status = CASE
			WHEN EXISTS (SELECT 1 FROM mod_versions WHERE mod_id = ? AND status = 'approved') THEN 'approved'
			WHEN EXISTS (SELECT 1 FROM mod_versions WHERE mod_id = ? AND status = 'pending') THEN 'pending'
			ELSE 'rejected' END
		WHERE id = ?
	`, modID, modID, modID)
	if err == nil {
		_, err = tx.ExecContext(ctx, `
			INSERT INTO moderation_decisions (version_id, admin_id, decision) VALUES (?, ?, ?)
		`, id, user.ID, request.Decision)
	}
	if err == nil && reason != "" {
		_, err = tx.ExecContext(ctx, "INSERT INTO moderation_feedback (version_id, reason) VALUES (?, ?)", id, reason)
	}
	var superseded []string
	if err == nil && request.Decision == "approved" {
		superseded, err = pruneOldCarVersions(ctx, tx, modID)
	}
	if err == nil {
		err = tx.Commit()
	}
	if err != nil {
		log.Printf("Moderation transaction failed for version %d: %v", id, err)
		fail(w, 500, "Could not save moderation decision")
		return
	}
	removePrunedFiles(a.Downloads.DataDir, modID, superseded)
	respond(w, 200, map[string]any{"id": id, "status": request.Decision})
}
