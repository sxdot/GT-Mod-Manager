package discord

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"gtmodmanager/server/internal/database"
)

func TestAnnounce(t *testing.T) {
	got := make(chan map[string]any, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/channels/42/messages" || r.Header.Get("Authorization") != "Bot tok" {
			t.Errorf("unexpected request %s %s", r.URL.Path, r.Header.Get("Authorization"))
		}
		var body map[string]any
		json.NewDecoder(r.Body).Decode(&body)
		got <- body
		w.Write([]byte(`{}`))
	}))
	defer server.Close()
	oldBase := apiBase
	apiBase = server.URL
	defer func() { apiBase = oldBase }()

	r := &Reminder{Token: "tok", PublicURL: "https://example.test", AnnounceChannelID: "42", AnnounceRoleID: "99", Client: server.Client()}
	r.Announce(database.RaceEvent{ID: 7, Title: "Aussie Cup", Game: "gt4r", Organizer: "sx",
		Description: "Line one\nLine two", StartsAt: 1800000000, Capacity: 12})

	select {
	case body := <-got:
		content := body["content"].(string)
		if !strings.HasPrefix(content, "<@&99> ") {
			t.Errorf("announcement does not ping the role:\n%s", content)
		}
		if roles := body["allowed_mentions"].(map[string]any)["roles"].([]any); len(roles) != 1 || roles[0] != "99" {
			t.Errorf("allowed role mentions = %v, want [99]", roles)
		}
		for _, want := range []string{"New race scheduled: Aussie Cup", "GT4-Revisited", "<t:1800000000:F>",
			"Organized by sx", "12 drivers max", "> Line one\n> Line two", "https://example.test/races#race-7"} {
			if !strings.Contains(content, want) {
				t.Errorf("announcement missing %q:\n%s", want, content)
			}
		}
		if parse := body["allowed_mentions"].(map[string]any)["parse"].([]any); len(parse) != 0 {
			t.Errorf("announcement allows mentions: %v", parse)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("no announcement sent")
	}
}

func TestReminderLabel(t *testing.T) {
	for left, want := range map[time.Duration]string{
		24*time.Hour - 59*time.Second:   "24-hour reminder",
		12*time.Hour - 40*time.Second:   "12-hour reminder",
		90*time.Minute - 59*time.Second: "90-minute reminder",
		30*time.Minute - 5*time.Second:  "30-minute reminder",
		135 * time.Minute:               "2-hour 15-minute reminder",
		4 * time.Minute:                 "4-minute reminder",
		10 * time.Second:                "Starting now",
	} {
		if got := reminderLabel(left); got != want {
			t.Errorf("reminderLabel(%v) = %q, want %q", left, got, want)
		}
	}
}
