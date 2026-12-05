package discord

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"gtmodmanager/server/internal/database"
	_ "modernc.org/sqlite"
)

func calendarDB(t *testing.T) *sql.DB {
	t.Helper()
	db, err := sql.Open("sqlite", filepath.Join(t.TempDir(), "discord.db"))
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	t.Cleanup(func() { db.Close() })
	if _, err = db.Exec(`PRAGMA foreign_keys=ON;CREATE TABLE users(id INTEGER PRIMARY KEY,username TEXT);INSERT INTO users VALUES(1,'admin');` + database.RacesSchema + database.RaceDiscordSchema); err != nil {
		t.Fatal(err)
	}
	return db
}
func queueCalendar(t *testing.T, db *sql.DB, kind string, before, after database.RaceEvent) {
	t.Helper()
	tx, err := db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	if err = database.QueueRaceDiscord(tx, kind, before, after); err != nil {
		t.Fatal(err)
	}
	if err = tx.Commit(); err != nil {
		t.Fatal(err)
	}
}
func TestCalendarAnnouncementsUpdateAndRetry(t *testing.T) {
	db := calendarDB(t)
	type request struct {
		Method, Path string
		Body         map[string]any
	}
	var mu sync.Mutex
	var requests []request
	failPatch := false
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		json.NewDecoder(r.Body).Decode(&body)
		mu.Lock()
		requests = append(requests, request{r.Method, r.URL.Path, body})
		shouldFail := failPatch && r.Method == http.MethodPatch
		if shouldFail {
			failPatch = false
		}
		mu.Unlock()
		if r.Header.Get("Authorization") != "Bot fixture" {
			t.Errorf("missing bot auth")
		}
		if shouldFail {
			http.Error(w, "temporary error", 502)
			return
		}
		if r.Method == http.MethodPost {
			w.Write([]byte(`{"id":"111"}`))
		} else {
			w.Write([]byte(`{}`))
		}
	}))
	defer server.Close()
	oldBase := apiBase
	apiBase = server.URL
	defer func() { apiBase = oldBase }()
	r := &Reminder{DB: db, Token: "fixture", AnnounceChannelID: "42", AnnounceRoleID: "99", PublicURL: "https://example.test", Client: server.Client()}
	before := database.RaceEvent{ID: 1, UserID: 1, Title: "Original race", Game: "gt3r", Organizer: "Fixture", StartsAt: time.Now().Add(48 * time.Hour).Unix(), TimeZone: "UTC", Capacity: 8}
	queueCalendar(t, db, "created", database.RaceEvent{}, before)
	r.calendarJobs(context.Background())
	var state string
	if err := db.QueryRow(`SELECT status FROM race_discord_jobs WHERE id=1`).Scan(&state); err != nil || state != "sent" {
		t.Fatal(state, err)
	}
	var message string
	if err := db.QueryRow(`SELECT message_id FROM race_announcement_messages WHERE event_id=1`).Scan(&message); err != nil || message != "111" {
		t.Fatal(message, err)
	}
	after := before
	after.StartsAt += 3600
	after.Title = "Rescheduled race"
	queueCalendar(t, db, "rescheduled", before, after)
	r.calendarJobs(context.Background())
	mu.Lock()
	got := append([]request(nil), requests...)
	mu.Unlock()
	if len(got) != 3 || got[1].Method != "PATCH" || got[1].Path != "/channels/42/messages/111" || !strings.Contains(got[1].Body["content"].(string), "Rescheduled race") {
		t.Fatalf("original announcement not updated: %+v", got)
	}
	notice := got[2].Body["content"].(string)
	if !strings.Contains(notice, "Race time changed") || !strings.Contains(notice, "Previous start:") || !strings.HasPrefix(notice, "<@&99>") {
		t.Fatal(notice)
	}
	if got[2].Body["enforce_nonce"] != true || got[2].Body["nonce"] == "" {
		t.Fatal("retry nonce missing")
	}
	mentions := got[1].Body["allowed_mentions"].(map[string]any)
	if len(mentions["parse"].([]any)) != 0 || len(mentions["roles"].([]any)) != 0 {
		t.Fatal("editing announcement would reping users", mentions)
	}
	r.calendarJobs(context.Background())
	mu.Lock()
	if len(requests) != 3 {
		t.Error("sent jobs were repeated")
	}
	mu.Unlock()
	changed := after
	changed.Description = "Updated details"
	queueCalendar(t, db, "updated", after, changed)
	mu.Lock()
	failPatch = true
	mu.Unlock()
	r.calendarJobs(context.Background())
	var attempts int
	var problem string
	if err := db.QueryRow(`SELECT status,attempts,last_error FROM race_discord_jobs WHERE id=3`).Scan(&state, &attempts, &problem); err != nil || state != "pending" || attempts != 1 || problem == "" {
		t.Fatalf("failed delivery not retained: %s %d %s %v", state, attempts, problem, err)
	}
	if _, err := db.Exec(`UPDATE race_discord_jobs SET next_attempt=0 WHERE id=3`); err != nil {
		t.Fatal(err)
	}
	r.calendarJobs(context.Background())
	if err := db.QueryRow(`SELECT status FROM race_discord_jobs WHERE id=3`).Scan(&state); err != nil || state != "sent" {
		t.Fatal(state, err)
	}
	queueCalendar(t, db, "deleted", changed, database.RaceEvent{})
	r.calendarJobs(context.Background())
	mu.Lock()
	last := requests[len(requests)-2:]
	mu.Unlock()
	if last[0].Method != "PATCH" || !strings.Contains(last[0].Body["content"].(string), "Race cancelled") || !strings.Contains(last[1].Body["content"].(string), "Race cancelled") {
		t.Fatal("cancelled race announcement remained active", last)
	}
}
func TestLegacyAnnouncementOnlyEditsBotOriginal(t *testing.T) {
	db := calendarDB(t)
	var patched string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/users/@me":
			w.Write([]byte(`{"id":"our-bot"}`))
		case r.Method == "GET":
			w.Write([]byte(`[{"id":"wrong-event","content":"New race scheduled: Other\nA description mentioning https://example.test/races#race-1\nRSVP here: https://example.test/races#race-10","author":{"id":"our-bot"}},{"id":"not-our-bot","content":"New race scheduled: Race\nhttps://example.test/races#race-1","author":{"id":"someone-else"}},{"id":"legacy-original","content":"New race scheduled: Race\nhttps://example.test/races#race-1","author":{"id":"our-bot"}}]`))
		case r.Method == "PATCH":
			patched = r.URL.Path
			w.Write([]byte(`{}`))
		default:
			t.Errorf("unexpected message creation: %s %s", r.Method, r.URL.Path)
			w.Write([]byte(`{"id":"unexpected"}`))
		}
	}))
	defer server.Close()
	oldBase := apiBase
	apiBase = server.URL
	defer func() { apiBase = oldBase }()
	e := database.RaceEvent{ID: 1, Title: "Correct title", Game: "gt4r", Organizer: "Fixture", StartsAt: 1800000000}
	r := &Reminder{DB: db, Token: "fixture", AnnounceChannelID: "42", PublicURL: "https://example.test", Client: server.Client()}
	queueCalendar(t, db, "updated", e, e)
	r.calendarJobs(context.Background())
	if patched != "/channels/42/messages/legacy-original" {
		t.Fatal("wrong legacy message selected", patched)
	}
}
func TestStaleReminderSkipped(t *testing.T) {
	db := calendarDB(t)
	if _, err := db.Exec(`INSERT INTO race_events(id,user_id,title,game,starts_at) VALUES(1,1,'Moved','gt3r',2000000000)`); err != nil {
		t.Fatal(err)
	}
	calls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { calls++; w.Write([]byte(`{}`)) }))
	defer server.Close()
	oldBase := apiBase
	apiBase = server.URL
	defer func() { apiBase = oldBase }()
	r := &Reminder{DB: db, Token: "fixture", Client: server.Client()}
	r.remind(context.Background(), database.RaceEvent{ID: 1, Title: "Old", Game: "gt3r", StartsAt: 1900000000, Signups: []database.RaceSignup{{DiscordName: "driver", Nickname: "Driver"}}})
	if calls != 0 {
		t.Fatal("stale reminder reached Discord")
	}
}

func TestCalendarHonorsDiscordRetryAfter(t *testing.T) {
	db := calendarDB(t)
	calls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		w.WriteHeader(429)
		w.Write([]byte(`{"retry_after":120}`))
	}))
	defer server.Close()
	old := apiBase
	apiBase = server.URL
	defer func() { apiBase = old }()
	r := &Reminder{DB: db, Token: "fixture", AnnounceChannelID: "42", PublicURL: "https://example.test", Client: server.Client()}
	queueCalendar(t, db, "created", database.RaceEvent{}, database.RaceEvent{ID: 1, Title: "Rate limited race"})
	r.calendarJobs(context.Background())
	r.calendarJobs(context.Background())
	var next int64
	var state string
	if err := db.QueryRow(`SELECT next_attempt,status FROM race_discord_jobs WHERE id=1`).Scan(&next, &state); err != nil {
		t.Fatal(err)
	}
	if calls != 1 || state != "pending" || next < time.Now().Add(119*time.Second).Unix() {
		t.Fatal("Discord retry-after was not respected", calls, state, next)
	}
}
