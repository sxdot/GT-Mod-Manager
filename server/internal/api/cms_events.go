package api

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"gtmodmanager/server/internal/database"
	"net/http"
	"strconv"
	"strings"
	"time"
)

type cmsEvent struct {
	DiscordQueued bool   `json:"discord_queued,omitempty"`
	ID            int64  `json:"id"`
	OwnerID       int64  `json:"owner_id"`
	Title         string `json:"title"`
	Game          string `json:"game"`
	Description   string `json:"description"`
	StartsAt      int64  `json:"starts_at"`
	TimeZone      string `json:"timezone"`
	Organizer     string `json:"organizer"`
	Capacity      int    `json:"capacity"`
	Signups       int    `json:"signups"`
	LocalTime     string `json:"local_time"`
	Revision      string `json:"revision"`
}

const cmsEventSelect = `SELECT e.id,e.user_id,e.title,e.game,e.description,e.starts_at,e.timezone,
 COALESCE(NULLIF(e.organizer_name,''),u.username),e.capacity,
 (SELECT COUNT(*) FROM race_signups s WHERE s.event_id=e.id)
 FROM race_events e JOIN users u ON u.id=e.user_id `

func scanCMSEvent(row interface{ Scan(...any) error }) (cmsEvent, error) {
	var e cmsEvent
	if err := row.Scan(&e.ID, &e.OwnerID, &e.Title, &e.Game, &e.Description, &e.StartsAt, &e.TimeZone, &e.Organizer, &e.Capacity, &e.Signups); err != nil {
		return e, err
	}
	zone, err := time.LoadLocation(e.TimeZone)
	if err != nil {
		zone = time.UTC
	}
	e.LocalTime = time.Unix(e.StartsAt, 0).In(zone).Format("2006-01-02T15:04")
	raw, _ := json.Marshal(e)
	sum := sha256.Sum256(raw)
	e.Revision = hex.EncodeToString(sum[:])
	return e, nil
}

type cmsEventQuery interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

func getCMSEvent(ctx context.Context, q cmsEventQuery, id int64) (cmsEvent, error) {
	return scanCMSEvent(q.QueryRowContext(ctx, cmsEventSelect+`WHERE e.id=?`, id))
}
func (a *CMSAPI) eventList(w http.ResponseWriter, r *http.Request) {
	if a.admin(w, r) == nil {
		return
	}
	query := r.URL.Query()
	q, scope := query.Get("q"), query.Get("scope")
	if len(q) > 240 || (scope != "" && scope != "all" && scope != "upcoming" && scope != "past") {
		fail(w, 400, "Invalid event filter")
		return
	}
	var before int64
	if raw := query.Get("before"); raw != "" {
		var err error
		before, err = strconv.ParseInt(raw, 10, 64)
		if err != nil || before < 0 {
			fail(w, 400, "Invalid event cursor")
			return
		}
	}
	now := time.Now().Unix()
	rows, err := a.Auth.DB.QueryContext(r.Context(), cmsEventSelect+`WHERE (?=0 OR e.id<?)
 AND (?='' OR instr(lower(e.title||' '||e.description||' '||e.organizer_name),lower(?))>0)
 AND (?<>'upcoming' OR e.starts_at>=?) AND (?<>'past' OR e.starts_at<?)
 ORDER BY e.id DESC LIMIT 51`, before, before, q, q, scope, now, scope, now)
	if err != nil {
		fail(w, 500, "Could not load events")
		return
	}
	defer rows.Close()
	events := []cmsEvent{}
	for rows.Next() {
		e, err := scanCMSEvent(rows)
		if err != nil {
			fail(w, 500, "Could not load events")
			return
		}
		events = append(events, e)
	}
	if rows.Err() != nil {
		fail(w, 500, "Could not load events")
		return
	}
	var next int64
	if len(events) > 50 {
		events = events[:50]
		next = events[49].ID
	}
	respond(w, 200, map[string]any{"events": events, "next": next})
}
func (a *CMSAPI) eventDetail(w http.ResponseWriter, r *http.Request) {
	if a.admin(w, r) == nil {
		return
	}
	e, err := getCMSEvent(r.Context(), a.Auth.DB, pathID(r, "id"))
	if errors.Is(err, sql.ErrNoRows) {
		fail(w, 404, "Event not found")
		return
	}
	if err != nil {
		fail(w, 500, "Could not load event")
		return
	}
	respond(w, 200, e)
}
func (e cmsEvent) raceEvent() database.RaceEvent {
	return database.RaceEvent{ID: e.ID, UserID: e.OwnerID, Title: e.Title, Game: e.Game, Description: e.Description, StartsAt: e.StartsAt, TimeZone: e.TimeZone, Organizer: e.Organizer, Capacity: e.Capacity}
}

type cmsEventInput struct {
	Title       string `json:"title"`
	Game        string `json:"game"`
	Description string `json:"description"`
	StartsAt    string `json:"starts_at"`
	TimeZone    string `json:"timezone"`
	Organizer   string `json:"organizer"`
	Capacity    int    `json:"capacity"`
	Revision    string `json:"revision"`
}

func (a *CMSAPI) eventSave(w http.ResponseWriter, r *http.Request) {
	user := a.admin(w, r)
	if user == nil {
		return
	}
	var req cmsEventInput
	if !a.mutation(w, r, &req) {
		return
	}
	title, ok := cleanText(req.Title, 80, false)
	if !ok || title == "" {
		fail(w, 400, "Title is required (80 characters max)")
		return
	}
	description, ok := cleanText(req.Description, 1000, true)
	if !ok {
		fail(w, 400, "Description must be at most 1000 characters")
		return
	}
	organizer := strings.TrimSpace(req.Organizer)
	if !ValidDiscordName(organizer) {
		fail(w, 400, "Organizer nickname must be 2–32 characters without mention syntax")
		return
	}
	if _, ok := database.RaceGames[req.Game]; !ok {
		fail(w, 400, "Choose GT3, GT4 or GT4 SpecII")
		return
	}
	if req.Capacity < 0 || req.Capacity > 64 {
		fail(w, 400, "Driver limit must be 0 (unlimited) to 64")
		return
	}
	if req.TimeZone == "" || len(req.TimeZone) > 64 || strings.EqualFold(req.TimeZone, "Local") {
		fail(w, 400, "Choose an IANA time zone")
		return
	}
	zone, err := time.LoadLocation(req.TimeZone)
	if err != nil {
		fail(w, 400, "Unknown time zone")
		return
	}
	start, err := time.ParseInLocation("2006-01-02T15:04", req.StartsAt, zone)
	if err != nil || start.Format("2006-01-02T15:04") != req.StartsAt {
		fail(w, 400, "Invalid local start time (check daylight saving time)")
		return
	}
	tx, err := a.Auth.DB.BeginTx(r.Context(), nil)
	if err != nil {
		fail(w, 500, "Could not start event edit")
		return
	}
	defer tx.Rollback()
	id := pathID(r, "id")
	create := r.Method == http.MethodPost
	var before cmsEvent
	if !create {
		before, err = getCMSEvent(r.Context(), tx, id)
		if errors.Is(err, sql.ErrNoRows) {
			fail(w, 404, "Event not found")
			return
		}
		if err != nil {
			fail(w, 500, "Could not load event")
			return
		}
		if req.Revision != before.Revision {
			fail(w, 409, "This event or its signups changed. Reload before saving")
			return
		}
		if req.Capacity > 0 && req.Capacity < before.Signups {
			fail(w, 409, "Driver limit cannot be below the number already signed up")
			return
		}
	}
	if create || start.Unix() != before.StartsAt {
		if start.Before(time.Now()) || start.After(time.Now().AddDate(1, 0, 0)) {
			fail(w, 400, "A new or rescheduled event must start in the next year")
			return
		}
	}
	if create {
		result, execErr := tx.ExecContext(r.Context(), `INSERT INTO race_events(user_id,organizer_name,title,game,description,starts_at,timezone,capacity) VALUES(?,?,?,?,?,?,?,?)`, user.ID, organizer, title, req.Game, description, start.Unix(), zone.String(), req.Capacity)
		if execErr != nil {
			fail(w, 500, "Could not create event")
			return
		}
		id, _ = result.LastInsertId()
	} else {
		_, err = tx.ExecContext(r.Context(), `UPDATE race_events SET organizer_name=?,title=?,game=?,description=?,starts_at=?,timezone=?,capacity=? WHERE id=?`, organizer, title, req.Game, description, start.Unix(), zone.String(), req.Capacity, id)
		if err != nil {
			fail(w, 500, "Could not update event")
			return
		}
	}
	if !create && start.Unix() != before.StartsAt {
		if _, err = tx.ExecContext(r.Context(), `DELETE FROM race_reminders WHERE event_id=?`, id); err != nil {
			fail(w, 500, "Could not reset reminder schedule")
			return
		}
		if _, err = tx.ExecContext(r.Context(), `UPDATE race_events SET reminded=0 WHERE id=?`, id); err != nil {
			fail(w, 500, "Could not reset reminder schedule")
			return
		}
	}
	after, err := getCMSEvent(r.Context(), tx, id)
	if err == nil {
		err = audit(tx, user.ID, "event", strconv.FormatInt(id, 10), before, after)
	}
	if err == nil && a.DiscordEnabled {
		kind := "updated"
		if create {
			kind = "created"
		} else if before.StartsAt != after.StartsAt {
			kind = "rescheduled"
		}
		err = database.QueueRaceDiscord(tx, kind, before.raceEvent(), after.raceEvent())
	}
	if err == nil {
		err = tx.Commit()
	}
	if err != nil {
		fail(w, 500, "Could not save event")
		return
	}
	after.DiscordQueued = a.DiscordEnabled
	status := 200
	if create {
		status = 201
	}
	respond(w, status, after)
}
func (a *CMSAPI) eventRemove(w http.ResponseWriter, r *http.Request) {
	user := a.admin(w, r)
	if user == nil {
		return
	}
	var req struct {
		Revision string `json:"revision"`
	}
	if !a.mutation(w, r, &req) {
		return
	}
	tx, err := a.Auth.DB.BeginTx(r.Context(), nil)
	if err != nil {
		fail(w, 500, "Could not start deletion")
		return
	}
	defer tx.Rollback()
	id := pathID(r, "id")
	before, err := getCMSEvent(r.Context(), tx, id)
	if errors.Is(err, sql.ErrNoRows) {
		fail(w, 404, "Event not found")
		return
	}
	if err != nil {
		fail(w, 500, "Could not load event")
		return
	}
	if req.Revision != before.Revision {
		fail(w, 409, "This event or its signups changed. Reload before deleting")
		return
	}
	if _, err = tx.ExecContext(r.Context(), `DELETE FROM race_events WHERE id=?`, id); err == nil {
		err = audit(tx, user.ID, "event", strconv.FormatInt(id, 10), before, map[string]bool{"deleted": true})
	}
	if err == nil && a.DiscordEnabled {
		err = database.QueueRaceDiscord(tx, "deleted", before.raceEvent(), database.RaceEvent{})
	}
	if err == nil {
		err = tx.Commit()
	}
	if err != nil {
		fail(w, 500, "Could not delete event")
		return
	}
	respond(w, 200, map[string]bool{"deleted": true, "discord_queued": a.DiscordEnabled})
}

func (a *CMSAPI) eventNotifications(w http.ResponseWriter, r *http.Request) {
	if a.admin(w, r) == nil {
		return
	}
	id, err := strconv.ParseInt(r.URL.Query().Get("event_id"), 10, 64)
	if err != nil || id < 1 {
		fail(w, 400, "Choose an event")
		return
	}
	rows, err := a.Auth.DB.QueryContext(r.Context(), `SELECT id,kind,status,attempts,last_error,created_at,COALESCE(completed_at,'') FROM race_discord_jobs WHERE event_id=? ORDER BY CASE WHEN status='pending' AND attempts>=8 THEN 0 ELSE 1 END,id DESC LIMIT 20`, id)
	if err != nil {
		fail(w, 500, "Could not load Discord delivery")
		return
	}
	defer rows.Close()
	jobs := []map[string]any{}
	for rows.Next() {
		var jid int64
		var kind, state, problem, created, completed string
		var attempts int
		if rows.Scan(&jid, &kind, &state, &attempts, &problem, &created, &completed) != nil {
			fail(w, 500, "Could not load Discord delivery")
			return
		}
		if state == "pending" {
			if attempts >= 8 {
				state = "failed"
			} else if attempts > 0 {
				state = "retrying"
			} else {
				state = "queued"
			}
		}
		jobs = append(jobs, map[string]any{"id": jid, "kind": kind, "status": state, "attempts": attempts, "error": problem, "created_at": created, "completed_at": completed})
	}
	if rows.Err() != nil {
		fail(w, 500, "Could not load Discord delivery")
		return
	}
	respond(w, 200, map[string]any{"enabled": a.DiscordEnabled, "jobs": jobs})
}
func (a *CMSAPI) retryEventNotification(w http.ResponseWriter, r *http.Request) {
	user := a.admin(w, r)
	if user == nil {
		return
	}
	var req struct{}
	if !a.mutation(w, r, &req) {
		return
	}
	if !a.DiscordEnabled {
		fail(w, 409, "Discord announcements are not configured")
		return
	}
	id := pathID(r, "id")
	tx, err := a.Auth.DB.BeginTx(r.Context(), nil)
	if err != nil {
		fail(w, 500, "Could not start retry")
		return
	}
	defer tx.Rollback()
	var eventID int64
	err = tx.QueryRowContext(r.Context(), `UPDATE race_discord_jobs SET attempts=0,next_attempt=0,last_error='' WHERE id=? AND status='pending' AND attempts>0 RETURNING event_id`, id).Scan(&eventID)
	if errors.Is(err, sql.ErrNoRows) {
		fail(w, 409, "This notification is already queued or sent")
		return
	}
	if err != nil {
		fail(w, 500, "Could not retry notification")
		return
	}
	err = audit(tx, user.ID, "event", strconv.FormatInt(eventID, 10), map[string]any{"notification_id": id}, map[string]bool{"retry_queued": true})
	if err == nil {
		err = tx.Commit()
	}
	if err != nil {
		fail(w, 500, "Could not retry notification")
		return
	}
	respond(w, 200, map[string]bool{"queued": true})
}
