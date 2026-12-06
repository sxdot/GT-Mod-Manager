package discord

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"gtmodmanager/server/internal/database"
)

func TestInterestedBecomeSignups(t *testing.T) {
	db := calendarDB(t)
	if err := database.MigrateRaces(context.Background(), db); err != nil {
		t.Fatal(err)
	}
	list := `[{"user":{"id":"1","username":"speedy","global_name":"Speedy G"},"member":{"nick":"Speedy"}},
 {"user":{"id":"2","username":"sitesigner","global_name":"Site"}},
 {"user":{"id":"3","username":"third","global_name":""}},
 {"user":{"id":"4","username":"somebot","bot":true}}]`
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasSuffix(r.URL.Path, "/guilds/7/scheduled-events/ev1/users") || r.URL.Query().Get("with_member") != "true" {
			t.Errorf("unexpected %s %s", r.Method, r.URL)
		}
		w.Write([]byte(list))
	}))
	defer server.Close()
	old := apiBase
	apiBase = server.URL
	defer func() { apiBase = old }()
	if _, err := db.Exec(`INSERT INTO race_events(id,user_id,title,game,starts_at,capacity) VALUES(1,1,'Cup','gt4r',?,3);
INSERT INTO race_scheduled_events VALUES(1,'7','ev1');
INSERT INTO race_signups(event_id,discord_name,nickname,cancel_hash) VALUES(1,'SiteSigner','Site person','h');`, time.Now().Add(time.Hour).Unix()); err != nil {
		t.Fatal(err)
	}
	r := &Reminder{DB: db, Token: "fixture", GuildID: "7", Client: server.Client()}
	r.syncInterested(context.Background())
	roster := func() string {
		rows, _ := db.Query(`SELECT nickname||':'||discord_interest FROM race_signups WHERE event_id=1 ORDER BY id`)
		defer rows.Close()
		var out []string
		for rows.Next() {
			var s string
			rows.Scan(&s)
			out = append(out, s)
		}
		return strings.Join(out, ",")
	}
	// The site signup stays as it was; the race's 3 places are filled; bots are skipped.
	if got := roster(); got != "Site person:0,Speedy:1,third:1" {
		t.Fatal(got)
	}
	// Someone no longer Interested is taken off, but only if the bot added them.
	list = `[{"user":{"id":"3","username":"third"}}]`
	r.syncInterested(context.Background())
	if got := roster(); got != "Site person:0,third:1" {
		t.Fatal(got)
	}
	r.syncInterested(context.Background())
	if got := roster(); got != "Site person:0,third:1" {
		t.Fatal("sync not stable:", got)
	}
}
