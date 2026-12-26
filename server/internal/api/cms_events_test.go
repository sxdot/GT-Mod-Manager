package api

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"gtmodmanager/server/internal/auth"
	"gtmodmanager/server/internal/database"
	"gtmodmanager/server/internal/web"
)

func TestCMSEventsAndNavigation(t *testing.T) {
	db, err := sql.Open("sqlite", filepath.Join(t.TempDir(), "events.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	if _, err = db.Exec(`PRAGMA foreign_keys=ON;` + testSchema + database.VersionPresentationSchema + database.PCSX2Schema + database.RacesSchema + database.RaceDiscordSchema); err != nil {
		t.Fatal(err)
	}
	session := func(role string) string {
		id, err := database.CreateUser(context.Background(), db, role, role+"@example.invalid", "unused", role)
		if err != nil {
			t.Fatal(err)
		}
		token, hash, err := auth.GenerateSessionToken()
		if err != nil {
			t.Fatal(err)
		}
		if err = database.CreateSession(context.Background(), db, id, hash, time.Now().Add(time.Hour)); err != nil {
			t.Fatal(err)
		}
		return token
	}
	contributor, admin := session("contributor"), session("admin")
	moderator := session("contributor-moderator")
	if _, err = db.Exec(`UPDATE users SET role = 'contributor', moderator = 1 WHERE username = 'contributor-moderator'`); err != nil {
		t.Fatal(err)
	}
	const origin = "https://gtmods.example.com"
	a := &CMSAPI{Auth: &AuthAPI{DB: db, PublicURL: origin}, DiscordEnabled: true}
	mux := http.NewServeMux()
	a.RegisterRoutes(mux)
	announcements := 0
	(&RaceAPI{Auth: a.Auth, OnCreate: func(database.RaceEvent) { announcements++ }}).RegisterRoutes(mux)
	if err = web.RegisterRoutes(mux, db, a.Auth.SessionUser); err != nil {
		t.Fatal(err)
	}
	request := func(method, path, token, requestOrigin string, body any, want int) []byte {
		t.Helper()
		raw := ""
		if body != nil {
			data, err := json.Marshal(body)
			if err != nil {
				t.Fatal(err)
			}
			raw = string(data)
		}
		r := httptest.NewRequest(method, path, strings.NewReader(raw))
		if token != "" {
			r.AddCookie(&http.Cookie{Name: cookieName, Value: token})
		}
		if body != nil {
			r.Header.Set("Content-Type", "application/json")
			r.Header.Set("Origin", requestOrigin)
			r.Header.Set("X-GTMods-CMS", "1")
		}
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("%s %s: got %d want %d: %s", method, path, w.Code, want, w.Body.String())
		}
		return w.Body.Bytes()
	}
	for _, path := range []string{"/api/v1/admin/events", "/api/v1/admin/events/1"} {
		request("GET", path, "", "", nil, 401)
		request("GET", path, contributor, "", nil, 403)
	}
	for _, method := range []string{"POST", "PUT", "DELETE"} {
		path := "/api/v1/admin/events/1"
		if method == "POST" {
			path = "/api/v1/admin/events"
		}
		request(method, path, contributor, origin, map[string]any{}, 403)
	}
	request("GET", "/admin/moderation", "", "", nil, 404)
	request("GET", "/admin/moderation", contributor, "", nil, 404)
	// a moderator has the submission queue, though not the catalog editor or the CMS's other pages
	request("GET", "/admin/moderation", moderator, "", nil, 200)
	request("GET", "/admin/catalog", moderator, "", nil, 404)
	request("GET", "/api/v1/admin/catalog", moderator, "", nil, 403)
	request("GET", "/api/v1/admin/events", moderator, "", nil, 403)
	moderation := string(request("GET", "/admin/moderation", admin, "", nil, 200))
	if !strings.Contains(moderation, `id="moderation-list"`) {
		t.Fatal("CMS moderation link has no page")
	}
	home := string(request("GET", "/mod-manager", admin, "", nil, 200))
	header := strings.Split(home, "</header>")[0]
	if strings.Contains(header, `id="moderation-button"`) || strings.Contains(header, `id="analytics-link"`) || !strings.Contains(header, `hidden>CMS</a>`) {
		t.Fatal("public admin navigation was not simplified")
	}
	cms := string(request("GET", "/admin/catalog", admin, "", nil, 200))
	if !strings.Contains(cms, `href="/admin/moderation"`) || !strings.Contains(cms, `href="/admin/analytics"`) || !strings.Contains(cms, `id="tab-events"`) {
		t.Fatal("admin tools missing from CMS")
	}
	zone, _ := time.LoadLocation("America/New_York")
	start := time.Now().Add(72 * time.Hour).Truncate(time.Minute)
	payload := cmsEventInput{Title: "CMS race", Game: "gt3r", Description: "A new calendar event", StartsAt: start.In(zone).Format("2006-01-02T15:04"), TimeZone: "America/New_York", Organizer: "Test organizer", Capacity: 8}
	request("POST", "/api/v1/admin/events", admin, "https://evil.example", payload, 403)
	request("POST", "/api/v1/admin/events", admin, origin, map[string]any{"unexpected": true}, 400)
	var created cmsEvent
	if err = json.Unmarshal(request("POST", "/api/v1/admin/events", admin, origin, payload, 201), &created); err != nil {
		t.Fatal(err)
	}
	if created.OwnerID != 2 || created.StartsAt != start.Unix() || len(created.Revision) != 64 {
		t.Fatalf("wrong created event: %+v", created)
	}
	public := string(request("GET", "/api/v1/races", "", "", nil, 200))
	if !strings.Contains(public, "CMS race") {
		t.Fatal("event not in public calendar")
	}
	result, err := db.Exec(`INSERT INTO race_events(user_id,organizer_name,title,game,description,starts_at,timezone,capacity) VALUES(1,'Other organizer','Other race','gt4r','Original',?,'UTC',4)`, start.Unix())
	if err != nil {
		t.Fatal(err)
	}
	id, _ := result.LastInsertId()
	path := fmt.Sprintf("/api/v1/admin/events/%d", id)
	if _, err = db.Exec(`INSERT INTO race_signups(event_id,discord_name,nickname,cancel_hash) VALUES(?,'driver_one','One','cancel-one'),(?,'driver_two','Two','cancel-two'); INSERT INTO race_reminders(event_id,lead_seconds) VALUES(?,3600)`, id, id, id); err != nil {
		t.Fatal(err)
	}
	var before cmsEvent
	json.Unmarshal(request("GET", path, admin, "", nil, 200), &before)
	edit := cmsEventInput{Title: "Edited by admin", Game: before.Game, Description: "Updated details", StartsAt: before.LocalTime, TimeZone: before.TimeZone, Organizer: before.Organizer, Capacity: 1, Revision: before.Revision}
	request("PUT", path, admin, origin, edit, 409)
	edit.Capacity = 0
	edit.StartsAt = time.Unix(before.StartsAt, 0).Add(6 * time.Hour).UTC().Format("2006-01-02T15:04")
	edit.TimeZone = "Europe/London"
	var after cmsEvent
	json.Unmarshal(request("PUT", path, admin, origin, edit, 200), &after)
	if after.OwnerID != 1 || after.Signups != 2 || after.Title != "Edited by admin" {
		t.Fatalf("edit lost original organizer or signups: %+v", after)
	}
	request("PUT", path, admin, origin, edit, 409)
	var n int
	if err = db.QueryRow(`SELECT COUNT(*) FROM race_reminders WHERE event_id=?`, id).Scan(&n); err != nil || n != 0 {
		t.Fatal("rescheduling did not reset reminder schedule", err)
	}
	oldDue, err := database.DueRaceReminders(context.Background(), db, time.Unix(before.StartsAt, 0).Add(-30*time.Minute), []time.Duration{time.Hour})
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range oldDue {
		if e.ID == id {
			t.Fatal("rescheduled race still uses old reminder time")
		}
	}
	newDue, err := database.DueRaceReminders(context.Background(), db, time.Unix(after.StartsAt, 0).Add(-30*time.Minute), []time.Duration{time.Hour})
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, e := range newDue {
		if e.ID == id {
			found = true
			if e.StartsAt != after.StartsAt || e.Title != after.Title {
				t.Fatal("reminder has stale event details")
			}
		}
	}
	if !found {
		t.Fatal("new reminder schedule did not become due")
	}
	if _, err = db.Exec(`INSERT INTO race_signups(event_id,discord_name,nickname,cancel_hash) VALUES(?,'third_driver','Three','cancel-three')`, id); err != nil {
		t.Fatal(err)
	}
	request("DELETE", path, admin, origin, map[string]any{"revision": after.Revision}, 409)
	json.Unmarshal(request("GET", path, admin, "", nil, 200), &after)
	request("DELETE", path, admin, origin, map[string]any{"revision": after.Revision}, 200)
	request("GET", path, admin, "", nil, 404)
	for _, table := range []string{"race_signups", "race_reminders"} {
		if err = db.QueryRow("SELECT COUNT(*) FROM "+table+" WHERE event_id=?", id).Scan(&n); err != nil || n != 0 {
			t.Fatalf("deletion left %s rows: %d %v", table, n, err)
		}
	}
	history := string(request("GET", fmt.Sprintf("/api/v1/admin/catalog-history?entity=event&key=%d", id), admin, "", nil, 200))
	if !strings.Contains(history, `"deleted":true`) || !strings.Contains(history, `"admin":"admin"`) {
		t.Fatal("event audit missing", history)
	}
	// Past entries can be corrected without forcing their start time into the future.
	past := time.Now().Add(-48 * time.Hour).Truncate(time.Minute)
	result, err = db.Exec(`INSERT INTO race_events(user_id,title,game,starts_at,organizer_name,timezone) VALUES(1,'Past race','gt3r',?,'Past organizer','UTC')`, past.Unix())
	if err != nil {
		t.Fatal(err)
	}
	pastID, _ := result.LastInsertId()
	pastPath := fmt.Sprintf("/api/v1/admin/events/%d", pastID)
	var old cmsEvent
	json.Unmarshal(request("GET", pastPath, admin, "", nil, 200), &old)
	pastEdit := cmsEventInput{Title: "Corrected past title", Game: old.Game, StartsAt: old.LocalTime, TimeZone: old.TimeZone, Organizer: old.Organizer, Revision: old.Revision}
	request("PUT", pastPath, admin, origin, pastEdit, 200)
	for _, scope := range []string{"past", "upcoming", "all"} {
		request("GET", "/api/v1/admin/events?scope="+scope, admin, "", nil, 200)
	}
	request("GET", "/api/v1/admin/events?scope=invalid", admin, "", nil, 400)
	bad := payload
	bad.TimeZone = "Not/AZone"
	request("POST", "/api/v1/admin/events", admin, origin, bad, 400)
	bad = payload
	bad.StartsAt = "2027-03-14T02:30"
	request("POST", "/api/v1/admin/events", admin, origin, bad, 400)
	// Saves commit notification jobs with their edits, including deleted-event tombstones.
	var jobs int
	if err = db.QueryRow(`SELECT COUNT(*) FROM race_discord_jobs`).Scan(&jobs); err != nil || jobs < 4 {
		t.Fatal("calendar changes did not queue bot updates", jobs, err)
	}
	request("GET", fmt.Sprintf("/api/v1/admin/event-notifications?event_id=%d", created.ID), admin, "", nil, 200)
	request("GET", fmt.Sprintf("/api/v1/admin/event-notifications?event_id=%d", created.ID), contributor, "", nil, 403)
	if _, err = db.Exec(`UPDATE race_discord_jobs SET attempts=8,last_error='temporary test failure' WHERE id=1`); err != nil {
		t.Fatal(err)
	}
	request("POST", "/api/v1/admin/event-notifications/1/retry", admin, "https://evil.example", map[string]any{}, 403)
	request("POST", "/api/v1/admin/event-notifications/1/retry", admin, origin, map[string]any{}, 200)
	if err = db.QueryRow(`SELECT attempts FROM race_discord_jobs WHERE id=1`).Scan(&n); err != nil || n != 0 {
		t.Fatal("retry did not reset attempts", n, err)
	}
	if announcements != 0 {
		t.Fatal("CMS edits bypassed durable notification queue")
	}
}
