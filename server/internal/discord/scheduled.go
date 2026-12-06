package discord

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log"
	"net/http"
	"strings"
	"time"

	"gtmodmanager/server/internal/database"
)

// A race's Discord server event lasts this long; races have no end time of their own.
const scheduledEventLength = 2 * time.Hour

func truncateRunes(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n-1]) + "…"
}

func (r *Reminder) scheduledEventBody(event database.RaceEvent) map[string]any {
	link := fmt.Sprintf("%s/races#race-%d", r.PublicURL, event.ID)
	var desc strings.Builder
	fmt.Fprintf(&desc, "%s race organized by %s", gameName(event.Game), event.Organizer)
	if event.Capacity > 0 {
		fmt.Fprintf(&desc, " · %d drivers max", event.Capacity)
	}
	if d := strings.TrimSpace(event.Description); d != "" {
		desc.WriteString("\n\n" + truncateRunes(d, 700))
	}
	desc.WriteString("\n\nSign up: " + link)
	start := time.Unix(event.StartsAt, 0).UTC()
	return map[string]any{
		"name":                 truncateRunes(event.Title+" ("+gameName(event.Game)+")", 100),
		"description":          truncateRunes(desc.String(), 1000),
		"scheduled_start_time": start.Format(time.RFC3339),
		"scheduled_end_time":   start.Add(scheduledEventLength).Format(time.RFC3339),
		"privacy_level":        2, // guild only
		"entity_type":          3, // external
		"entity_metadata":      map[string]any{"location": truncateRunes(link, 100)},
	}
}

// retryable reports whether a failed Discord call should hold the calendar job for a retry.
// Other failures (a race already under way, missing permission) are logged and skipped so
// they never block the race's announcements.
func retryable(err error) bool {
	var e *discordHTTPError
	if !errors.As(err, &e) {
		return true // network errors
	}
	return e.Status == http.StatusTooManyRequests || e.Status >= 500
}

// syncScheduledEvent creates, updates or deletes the Discord server event of a race.
func (r *Reminder) syncScheduledEvent(ctx context.Context, event database.RaceEvent, deleted bool) error {
	if r.GuildID == "" || event.ID == 0 {
		return nil
	}
	var guild, id string
	err := r.DB.QueryRowContext(ctx, `SELECT guild_id,scheduled_id FROM race_scheduled_events WHERE event_id=?`, event.ID).Scan(&guild, &id)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if deleted {
		if id == "" {
			return nil
		}
		err = r.call(ctx, http.MethodDelete, "/guilds/"+guild+"/scheduled-events/"+id, nil, nil)
		if err != nil && !statusIs(err, http.StatusNotFound) {
			if retryable(err) {
				return err
			}
			log.Printf("Race %d: delete Discord event: %v", event.ID, err)
		}
		if _, err = r.DB.ExecContext(ctx, `DELETE FROM race_scheduled_events WHERE event_id=?`, event.ID); err != nil {
			return err
		}
		return r.removeEventPost(ctx, event.ID)
	}
	// Discord refuses events that start in the past; one already under way is left alone.
	if event.StartsAt <= time.Now().Add(time.Minute).Unix() {
		return nil
	}
	body := r.scheduledEventBody(event)
	if id != "" {
		err = r.call(ctx, http.MethodPatch, "/guilds/"+guild+"/scheduled-events/"+id, body, nil)
		if err == nil {
			return nil
		}
		if !statusIs(err, http.StatusNotFound) {
			if retryable(err) {
				return err
			}
			log.Printf("Race %d: update Discord event: %v", event.ID, err)
			return nil
		}
		// Deleted by hand in Discord: make a new one, and drop the post linking the old one.
		if err = r.removeEventPost(ctx, event.ID); err != nil {
			return err
		}
	}
	var created struct {
		ID string `json:"id"`
	}
	if err = r.call(ctx, http.MethodPost, "/guilds/"+r.GuildID+"/scheduled-events", body, &created); err != nil {
		if retryable(err) {
			return err
		}
		log.Printf("Race %d: create Discord event: %v", event.ID, err)
		if r.eventFailed == nil {
			r.eventFailed = map[int64]time.Time{}
		}
		r.eventFailed[event.ID] = time.Now()
		return nil
	}
	if created.ID == "" {
		return fmt.Errorf("Discord did not return an event ID")
	}
	_, err = r.DB.ExecContext(ctx, `INSERT INTO race_scheduled_events(event_id,guild_id,scheduled_id) VALUES(?,?,?)
 ON CONFLICT(event_id) DO UPDATE SET guild_id=excluded.guild_id,scheduled_id=excluded.scheduled_id`, event.ID, r.GuildID, created.ID)
	if err != nil {
		return err
	}
	r.postEventLinks(ctx)
	return nil
}

// postEventLinks posts each Discord event's link, which Discord shows as the event's card,
// in the announcement channel once. A failure is logged and tried again on the next minute.
func (r *Reminder) postEventLinks(ctx context.Context) {
	if r.AnnounceChannelID == "" {
		return
	}
	rows, err := r.DB.QueryContext(ctx, `SELECT s.event_id,s.guild_id,s.scheduled_id FROM race_scheduled_events s
 WHERE NOT EXISTS(SELECT 1 FROM race_event_posts p WHERE p.event_id=s.event_id) ORDER BY s.event_id`)
	if err != nil {
		log.Printf("Discord event posts: %v", err)
		return
	}
	type pending struct {
		event     int64
		guild, id string
	}
	var todo []pending
	for rows.Next() {
		var p pending
		if rows.Scan(&p.event, &p.guild, &p.id) == nil {
			todo = append(todo, p)
		}
	}
	rows.Close()
	for _, p := range todo {
		link := fmt.Sprintf("https://discord.com/events/%s/%s", p.guild, p.id)
		messageID, err := r.postCalendar(ctx, r.AnnounceChannelID, "📅 Discord event — tap **Interested** to get Discord's own reminder:\n"+link, "e"+p.id, nil)
		if err != nil {
			log.Printf("Race %d: post Discord event link: %v", p.event, err)
			return
		}
		if _, err = r.DB.ExecContext(ctx, `INSERT OR REPLACE INTO race_event_posts(event_id,channel_id,message_id) VALUES(?,?,?)`, p.event, r.AnnounceChannelID, messageID); err != nil {
			log.Printf("Race %d: store Discord event post: %v", p.event, err)
			return
		}
	}
}

// removeEventPost deletes the post linking a race's Discord event, which no longer exists.
func (r *Reminder) removeEventPost(ctx context.Context, eventID int64) error {
	var channel, message string
	err := r.DB.QueryRowContext(ctx, `SELECT channel_id,message_id FROM race_event_posts WHERE event_id=?`, eventID).Scan(&channel, &message)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	err = r.call(ctx, http.MethodDelete, "/channels/"+channel+"/messages/"+message, nil, nil)
	if err != nil && !statusIs(err, http.StatusNotFound) {
		if retryable(err) {
			return err
		}
		log.Printf("Race %d: delete Discord event post: %v", eventID, err)
	}
	_, err = r.DB.ExecContext(ctx, `DELETE FROM race_event_posts WHERE event_id=?`, eventID)
	return err
}

// backfillScheduledEvents gives upcoming races that predate server events (or whose
// creation failed) a Discord event. Races with a calendar job still queued wait for it.
func (r *Reminder) backfillScheduledEvents(ctx context.Context) {
	if r.GuildID == "" || r.AnnounceChannelID == "" {
		return
	}
	r.postEventLinks(ctx)
	races, err := database.UpcomingRaces(ctx, r.DB, time.Now().Add(time.Minute))
	if err != nil {
		log.Printf("Discord events backfill: %v", err)
		return
	}
	for _, race := range races {
		var missing bool
		err := r.DB.QueryRowContext(ctx, `SELECT NOT EXISTS(SELECT 1 FROM race_scheduled_events WHERE event_id=?)
 AND NOT EXISTS(SELECT 1 FROM race_discord_jobs WHERE event_id=? AND status='pending')`, race.ID, race.ID).Scan(&missing)
		if err != nil || !missing || time.Since(r.eventFailed[race.ID]) < time.Hour {
			continue
		}
		if err := r.syncScheduledEvent(ctx, race, false); err != nil {
			log.Printf("Race %d: Discord event: %v", race.ID, err)
			return
		}
	}
}
