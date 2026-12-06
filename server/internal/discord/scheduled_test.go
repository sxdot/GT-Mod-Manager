package discord

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"gtmodmanager/server/internal/database"
)

type recorded struct {
	Method, Path string
	Body         map[string]any
}

func eventServer(t *testing.T, refuse *bool) (*httptest.Server, func() []recorded) {
	var mu sync.Mutex
	var got []recorded
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		json.NewDecoder(r.Body).Decode(&body)
		mu.Lock()
		got = append(got, recorded{r.Method, r.URL.Path, body})
		mu.Unlock()
		if strings.Contains(r.URL.Path, "scheduled-events") && refuse != nil && *refuse {
			http.Error(w, `{"message":"Missing Permissions","code":50013}`, 403)
			return
		}
		switch {
		case r.Method == http.MethodPost && strings.Contains(r.URL.Path, "scheduled-events"):
			w.Write([]byte(`{"id":"ev1"}`))
		case r.Method == http.MethodPost:
			w.Write([]byte(`{"id":"msg1"}`))
		default:
			w.Write([]byte(`{}`))
		}
	}))
	t.Cleanup(server.Close)
	old := apiBase
	apiBase = server.URL
	t.Cleanup(func() { apiBase = old })
	return server, func() []recorded { mu.Lock(); defer mu.Unlock(); return append([]recorded(nil), got...) }
}

func eventsTo(rs []recorded) []recorded {
	var out []recorded
	for _, r := range rs {
		if strings.Contains(r.Path, "scheduled-events") {
			out = append(out, r)
		}
	}
	return out
}

func TestScheduledEventFollowsRace(t *testing.T) {
	db := calendarDB(t)
	server, requests := eventServer(t, nil)
	r := &Reminder{DB: db, Token: "fixture", GuildID: "7", AnnounceChannelID: "42", PublicURL: "https://example.test", Client: server.Client()}
	race := database.RaceEvent{ID: 1, UserID: 1, Title: "Sunday Cup", Game: "gt4r", Organizer: "Fixture", Description: "Bring a 400 PP car.", StartsAt: time.Now().Add(48 * time.Hour).Unix(), Capacity: 12}
	queueCalendar(t, db, "created", database.RaceEvent{}, race)
	r.calendarJobs(context.Background())
	ev := eventsTo(requests())
	if len(ev) != 1 || ev[0].Method != "POST" || ev[0].Path != "/guilds/7/scheduled-events" {
		t.Fatalf("event not created: %+v", ev)
	}
	b := ev[0].Body
	start := time.Unix(race.StartsAt, 0).UTC()
	if b["name"] != "Sunday Cup (GT4-Revisited)" || b["entity_type"] != float64(3) || b["privacy_level"] != float64(2) ||
		b["scheduled_start_time"] != start.Format(time.RFC3339) || b["scheduled_end_time"] != start.Add(2*time.Hour).Format(time.RFC3339) ||
		b["entity_metadata"].(map[string]any)["location"] != "https://example.test/races#race-1" ||
		!strings.Contains(b["description"].(string), "Bring a 400 PP car.") {
		t.Fatalf("bad event body: %+v", b)
	}
	var linkPost *recorded
	for _, q := range requests() {
		if q.Method == "POST" && q.Path == "/channels/42/messages" && strings.Contains(q.Body["content"].(string), "https://discord.com/events/7/ev1") {
			q := q
			linkPost = &q
		}
	}
	if linkPost == nil {
		t.Fatal("event link not posted in the announcement channel")
	}
	if m := linkPost.Body["allowed_mentions"].(map[string]any); len(m["roles"].([]any)) != 0 {
		t.Fatal("event link post pings")
	}
	posted := len(requests())
	r.backfillScheduledEvents(context.Background())
	if len(requests()) != posted {
		t.Fatal("event link posted twice")
	}
	moved := race
	moved.StartsAt += 3600
	queueCalendar(t, db, "rescheduled", race, moved)
	r.calendarJobs(context.Background())
	ev = eventsTo(requests())
	if len(ev) != 2 || ev[1].Method != "PATCH" || ev[1].Path != "/guilds/7/scheduled-events/ev1" ||
		ev[1].Body["scheduled_start_time"] != time.Unix(moved.StartsAt, 0).UTC().Format(time.RFC3339) {
		t.Fatalf("event not moved: %+v", ev)
	}
	queueCalendar(t, db, "deleted", moved, database.RaceEvent{})
	r.calendarJobs(context.Background())
	ev = eventsTo(requests())
	if len(ev) != 3 || ev[2].Method != "DELETE" || ev[2].Path != "/guilds/7/scheduled-events/ev1" {
		t.Fatalf("event not deleted: %+v", ev)
	}
	deletedPost := false
	for _, q := range requests() {
		if q.Method == "DELETE" && q.Path == "/channels/42/messages/msg1" {
			deletedPost = true
		}
	}
	var n int
	db.QueryRow(`SELECT (SELECT COUNT(*) FROM race_scheduled_events)+(SELECT COUNT(*) FROM race_event_posts)`).Scan(&n)
	if n != 0 || !deletedPost {
		t.Fatal("cancelled race's event or its post left behind", n, deletedPost)
	}
}

func TestScheduledEventBackfillAndRefusal(t *testing.T) {
	db := calendarDB(t)
	refuse := true
	server, requests := eventServer(t, &refuse)
	start := time.Now().Add(24 * time.Hour).Unix()
	if _, err := db.Exec(`INSERT INTO race_events(id,user_id,title,game,starts_at) VALUES(1,1,'Old race','gt3r',?),(2,1,'Past race','gt3r',?)`, start, time.Now().Add(-time.Hour).Unix()); err != nil {
		t.Fatal(err)
	}
	r := &Reminder{DB: db, Token: "fixture", GuildID: "7", AnnounceChannelID: "42", PublicURL: "https://example.test", Client: server.Client()}
	// A refused event never blocks the announcement job.
	queueCalendar(t, db, "updated", database.RaceEvent{ID: 1, Title: "Old race", Game: "gt3r", StartsAt: start}, database.RaceEvent{ID: 1, Title: "Old race", Game: "gt3r", StartsAt: start})
	if _, err := db.Exec(`INSERT INTO race_announcement_messages VALUES(1,'42','m')`); err != nil {
		t.Fatal(err)
	}
	r.calendarJobs(context.Background())
	var state string
	if db.QueryRow(`SELECT status FROM race_discord_jobs WHERE id=1`).Scan(&state); state != "sent" {
		t.Fatal("refused Discord event blocked the announcement:", state)
	}
	// Refusals are not retried every minute.
	r.backfillScheduledEvents(context.Background())
	if n := len(eventsTo(requests())); n != 1 {
		t.Fatal("refused event retried at once:", n)
	}
	refuse = false
	r.eventFailed = nil
	r.backfillScheduledEvents(context.Background())
	ev := eventsTo(requests())
	if len(ev) != 2 || ev[1].Method != "POST" || ev[1].Body["name"] != "Old race (GT3-Revisited)" {
		t.Fatalf("upcoming race not backfilled (and past race skipped): %+v", ev)
	}
	r.backfillScheduledEvents(context.Background())
	if n := len(eventsTo(requests())); n != 2 {
		t.Fatal("backfill repeated:", n)
	}
	var post string
	if db.QueryRow(`SELECT message_id FROM race_event_posts WHERE event_id=1`).Scan(&post); post != "msg1" {
		t.Fatal("backfilled event's link not posted")
	}
}
