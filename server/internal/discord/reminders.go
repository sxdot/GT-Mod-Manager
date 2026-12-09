// Package discord sends race reminders through a Discord bot using the REST API.
package discord

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"strings"
	"time"

	"gtmodmanager/server/internal/database"
)

var apiBase = "https://discord.com/api/v10"

type Reminder struct {
	DB        *sql.DB
	Token     string
	GuildID   string
	ChannelID string          // optional channel that gets a summary with @mentions
	Leads     []time.Duration // sorted shortest first
	PublicURL string
	Client    *http.Client

	AnnounceChannelID string // optional channel told about newly scheduled races
	AnnounceRoleID    string // optional role pinged by announcements

	eventFailed map[int64]time.Time // races whose Discord event Discord refused, by when
}

// Run checks for due reminders every minute until ctx ends.
func (r *Reminder) Run(ctx context.Context) {
	if r.Client == nil {
		r.Client = &http.Client{Timeout: 15 * time.Second}
	}
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()
	jobs := time.NewTicker(2 * time.Second)
	defer jobs.Stop()
	r.calendarJobs(ctx)
	r.tick(ctx)
	r.backfillScheduledEvents(ctx)
	r.syncInterested(ctx)
	for {
		select {
		case <-ctx.Done():
			return
		case <-jobs.C:
			r.calendarJobs(ctx)
		case <-ticker.C:
			r.tick(ctx)
			r.backfillScheduledEvents(ctx)
			r.syncInterested(ctx)
		}
	}
}

func (r *Reminder) tick(ctx context.Context) {
	events, err := database.DueRaceReminders(ctx, r.DB, time.Now(), r.Leads)
	if err != nil {
		log.Printf("Race reminders: %v", err)
		return
	}
	for _, event := range events {
		r.remind(ctx, event)
	}
}

func gameName(game string) string {
	if game == "gt3r" {
		return "GT3-Revisited"
	}
	return "GT4-Revisited"
}

// reminderLabel names a reminder by the time left when it is sent, such as "90-minute
// reminder". The bot checks once a minute, so times are rounded to five minutes.
func reminderLabel(left time.Duration) string {
	minutes := int(left.Round(time.Minute) / time.Minute)
	if minutes >= 10 {
		minutes = int(left.Round(5*time.Minute) / time.Minute)
	}
	switch {
	case minutes < 1:
		return "Starting now"
	case minutes < 120:
		return fmt.Sprintf("%d-minute reminder", minutes)
	case minutes%60 == 0:
		return fmt.Sprintf("%d-hour reminder", minutes/60)
	}
	return fmt.Sprintf("%d-hour %d-minute reminder", minutes/60, minutes%60)
}

func (r *Reminder) remind(ctx context.Context, event database.RaceEvent) {
	var currentStart int64
	if err := r.DB.QueryRowContext(ctx, `SELECT starts_at,title,game FROM race_events WHERE id=?`, event.ID).Scan(&currentStart, &event.Title, &event.Game); err != nil || currentStart != event.StartsAt {
		return
	}
	// Discord rounds its live countdown to whole hours, so state the time left ourselves.
	label := reminderLabel(time.Until(time.Unix(event.StartsAt, 0)))
	when := fmt.Sprintf("<t:%d:F>", event.StartsAt)
	link := r.PublicURL + "/races#race-" + fmt.Sprint(event.ID)
	var mentioned, unmatched, failed []string
	for _, signup := range event.Signups {
		if err := r.DB.QueryRowContext(ctx, `SELECT starts_at FROM race_events WHERE id=?`, event.ID).Scan(&currentStart); err != nil || currentStart != event.StartsAt {
			return
		}
		userID, err := r.findMember(ctx, signup.DiscordName)
		if err != nil {
			log.Printf("Race %d: look up %q: %v", event.ID, signup.DiscordName, err)
		}
		if userID == "" {
			unmatched = append(unmatched, signup.Nickname)
			continue
		}
		mentioned = append(mentioned, userID)
		message := fmt.Sprintf("🏁 **%s:** you're signed up for **%s** (%s) starting %s.\n%s",
			label, event.Title, gameName(event.Game), when, link)
		if err := r.dm(ctx, userID, message); err != nil {
			log.Printf("Race %d: DM %q: %v", event.ID, signup.DiscordName, err)
			failed = append(failed, signup.DiscordName)
		}
	}
	log.Printf("Race %d reminders: %d DMs, %d names not found, %d DMs failed",
		event.ID, len(mentioned)-len(failed), len(unmatched), len(failed))

	if r.ChannelID == "" || len(event.Signups) == 0 {
		return
	}
	var b strings.Builder
	fmt.Fprintf(&b, "🏁 **%s: %s** (%s) starts %s\n", label, event.Title, gameName(event.Game), when)
	for _, id := range mentioned {
		fmt.Fprintf(&b, "<@%s> ", id)
	}
	if len(unmatched) > 0 {
		fmt.Fprintf(&b, "\nAlso signed up: %s", strings.Join(unmatched, ", "))
	}
	fmt.Fprintf(&b, "\n%s", link)
	if err := r.send(ctx, r.ChannelID, b.String(), mentioned); err != nil {
		log.Printf("Race %d: channel reminder: %v", event.ID, err)
	}
}

// Announce posts a newly scheduled race to the announcement channel. It runs in
// the background so the web request is not held up by Discord.
func (r *Reminder) Announce(event database.RaceEvent) {
	if r.AnnounceChannelID == "" {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		var b strings.Builder
		var roles []string
		if r.AnnounceRoleID != "" {
			fmt.Fprintf(&b, "<@&%s> ", r.AnnounceRoleID)
			roles = []string{r.AnnounceRoleID}
		}
		fmt.Fprintf(&b, "🏁 **New race scheduled: %s** (%s)\n", event.Title, gameName(event.Game))
		fmt.Fprintf(&b, "🕒 <t:%d:F> (<t:%d:R>) · shown in your own time zone\n", event.StartsAt, event.StartsAt)
		fmt.Fprintf(&b, "Organized by %s", event.Organizer)
		if event.Capacity > 0 {
			fmt.Fprintf(&b, " · %d drivers max", event.Capacity)
		}
		if desc := []rune(event.Description); len(desc) > 0 {
			if len(desc) > 400 {
				desc = append(desc[:400], '…')
			}
			fmt.Fprintf(&b, "\n> %s", strings.ReplaceAll(string(desc), "\n", "\n> "))
		}
		fmt.Fprintf(&b, "\n\nRSVP here: %s/races#race-%d", r.PublicURL, event.ID)
		if err := r.sendMentions(ctx, r.AnnounceChannelID, b.String(), nil, roles); err != nil {
			log.Printf("Race %d: announcement: %v", event.ID, err)
			return
		}
		log.Printf("Race %d announced", event.ID)
	}()
}

type member struct {
	Nick *string `json:"nick"`
	User struct {
		ID         string  `json:"id"`
		Username   string  `json:"username"`
		GlobalName *string `json:"global_name"`
	} `json:"user"`
}

// findMember resolves a typed name to a guild member ID, matching username first,
// then server nickname, then display name. It returns "" when nothing matches exactly.
func (r *Reminder) findMember(ctx context.Context, name string) (string, error) {
	var members []member
	path := fmt.Sprintf("/guilds/%s/members/search?limit=25&query=%s", r.GuildID, url.QueryEscape(name))
	if err := r.call(ctx, http.MethodGet, path, nil, &members); err != nil {
		return "", err
	}
	match := func(get func(member) string) string {
		for _, m := range members {
			if strings.EqualFold(get(m), name) {
				return m.User.ID
			}
		}
		return ""
	}
	deref := func(s *string) string {
		if s == nil {
			return ""
		}
		return *s
	}
	if id := match(func(m member) string { return m.User.Username }); id != "" {
		return id, nil
	}
	if id := match(func(m member) string { return deref(m.Nick) }); id != "" {
		return id, nil
	}
	return match(func(m member) string { return deref(m.User.GlobalName) }), nil
}

func (r *Reminder) dm(ctx context.Context, userID, content string) error {
	var channel struct {
		ID string `json:"id"`
	}
	if err := r.call(ctx, http.MethodPost, "/users/@me/channels",
		map[string]string{"recipient_id": userID}, &channel); err != nil {
		return err
	}
	return r.send(ctx, channel.ID, content, nil)
}

func (r *Reminder) send(ctx context.Context, channelID, content string, users []string) error {
	return r.sendMentions(ctx, channelID, content, users, nil)
}

// sendMentions posts a message that may ping only the listed users and roles.
func (r *Reminder) sendMentions(ctx context.Context, channelID, content string, users, roles []string) error {
	if users == nil {
		users = []string{}
	}
	if roles == nil {
		roles = []string{}
	}
	if len(content) > 1900 {
		content = content[:1900] + "…"
	}
	body := map[string]any{
		"content":          content,
		"allowed_mentions": map[string]any{"parse": []string{}, "users": users, "roles": roles},
	}
	return r.call(ctx, http.MethodPost, "/channels/"+channelID+"/messages", body, nil)
}

func (r *Reminder) call(ctx context.Context, method, path string, body, out any) error {
	for attempt := 0; ; attempt++ {
		var reader io.Reader
		if body != nil {
			data, err := json.Marshal(body)
			if err != nil {
				return err
			}
			reader = bytes.NewReader(data)
		}
		req, err := http.NewRequestWithContext(ctx, method, apiBase+path, reader)
		if err != nil {
			return err
		}
		req.Header.Set("Authorization", "Bot "+r.Token)
		req.Header.Set("User-Agent", "DiscordBot ("+r.PublicURL+", 1.0)")
		if body != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		resp, err := r.Client.Do(req)
		if err != nil {
			return err
		}
		data, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
		resp.Body.Close()
		if resp.StatusCode == http.StatusTooManyRequests {
			var limit struct {
				RetryAfter float64 `json:"retry_after"`
			}
			json.Unmarshal(data, &limit)
			wait := time.Duration(limit.RetryAfter*float64(time.Second)) + 100*time.Millisecond
			if limit.RetryAfter <= 0 {
				if headerWait, err := time.ParseDuration(resp.Header.Get("Retry-After") + "s"); err == nil {
					wait = headerWait + 100*time.Millisecond
				}
			}
			if wait < time.Second {
				wait = time.Second
			}
			if wait > 30*time.Second || attempt >= 3 {
				return &discordHTTPError{Status: resp.StatusCode, RetryAfter: wait, Detail: fmt.Sprintf("Discord rate limited; retry after %s", wait.Round(time.Second))}
			}
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(wait):
			}
			continue
		}
		if resp.StatusCode >= 300 {
			return &discordHTTPError{Status: resp.StatusCode, Detail: fmt.Sprintf("discord %s %s: %s: %.200s", method, strings.Split(path, "?")[0], resp.Status, data)}
		}
		if out != nil {
			return json.Unmarshal(data, out)
		}
		return nil
	}
}
