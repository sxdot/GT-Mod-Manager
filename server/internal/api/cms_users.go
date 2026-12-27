package api

import (
	"database/sql"
	"errors"
	"log"
	"net/http"
	"strconv"
	"strings"
)

type cmsUser struct {
	ID        int64  `json:"id"`
	Username  string `json:"username"`
	Role      string `json:"role"`
	Moderator bool   `json:"moderator"`
	Trusted   bool   `json:"trusted"`
	Mods      int64  `json:"mods"`
	Pending   int64  `json:"pending"` // uploads waiting for moderation
}

// userList gives the trusted users, or with a search every user whose name contains it, by name.
func (a *CMSAPI) userList(w http.ResponseWriter, r *http.Request) {
	if a.admin(w, r) == nil {
		return
	}
	q, after := strings.TrimSpace(r.URL.Query().Get("q")), r.URL.Query().Get("after")
	if len(q) > 240 || len(after) > 240 {
		fail(w, 400, "Search is too long")
		return
	}
	const pageSize = 50
	rows, err := a.Auth.DB.QueryContext(r.Context(), `SELECT u.id,u.username,u.role,u.moderator,u.trusted,
		(SELECT COUNT(*) FROM mods m WHERE m.user_id=u.id),
		(SELECT COUNT(*) FROM mod_versions v JOIN mods m ON m.id=v.mod_id WHERE m.user_id=u.id AND v.status='pending')
		FROM users u WHERE (?='' OR u.username COLLATE NOCASE > ?)
		AND CASE WHEN ?='' THEN u.trusted=1 ELSE instr(lower(u.username),lower(?))>0 END
		ORDER BY u.username COLLATE NOCASE LIMIT ?`, after, after, q, q, pageSize+1)
	if err != nil {
		fail(w, 500, "Could not load users")
		return
	}
	defer rows.Close()
	users := []cmsUser{}
	for rows.Next() {
		var u cmsUser
		if err := rows.Scan(&u.ID, &u.Username, &u.Role, &u.Moderator, &u.Trusted, &u.Mods, &u.Pending); err != nil {
			fail(w, 500, "Could not load users")
			return
		}
		users = append(users, u)
	}
	if rows.Err() != nil {
		fail(w, 500, "Could not load users")
		return
	}
	next := ""
	if len(users) > pageSize {
		users = users[:pageSize]
		next = users[pageSize-1].Username
	}
	respond(w, 200, map[string]any{"users": users, "next": next})
}

// userSave makes a user trusted, or no longer so. Uploads already waiting keep waiting.
func (a *CMSAPI) userSave(w http.ResponseWriter, r *http.Request) {
	admin := a.admin(w, r)
	if admin == nil {
		return
	}
	var req struct {
		Trusted *bool `json:"trusted"`
	}
	if !a.mutation(w, r, &req) {
		return
	}
	if req.Trusted == nil {
		fail(w, 400, "Invalid editor data")
		return
	}
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	tx, err := a.Auth.DB.BeginTx(r.Context(), nil)
	if err != nil {
		fail(w, 500, "Could not start edit")
		return
	}
	defer tx.Rollback()
	type state struct {
		Username string `json:"username"`
		Trusted  bool   `json:"trusted"`
	}
	after := state{Trusted: *req.Trusted}
	err = tx.QueryRowContext(r.Context(), `UPDATE users SET trusted=? WHERE id=? AND trusted<>? RETURNING username`,
		after.Trusted, id, after.Trusted).Scan(&after.Username)
	if errors.Is(err, sql.ErrNoRows) {
		// No such user, or nothing to change.
		err = tx.QueryRowContext(r.Context(), `SELECT username FROM users WHERE id=?`, id).Scan(&after.Username)
		if errors.Is(err, sql.ErrNoRows) {
			fail(w, 404, "User not found")
			return
		}
	} else if err == nil {
		err = audit(tx, admin.ID, "user", strconv.FormatInt(id, 10), state{after.Username, !after.Trusted}, after)
	}
	if err == nil {
		err = tx.Commit()
	}
	if err != nil {
		log.Printf("Trusted user edit failed for user %d: %v", id, err)
		fail(w, 500, "Could not save user")
		return
	}
	respond(w, 200, map[string]any{"id": id, "username": after.Username, "trusted": after.Trusted})
}
