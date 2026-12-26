package discord

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"gtmodmanager/server/internal/database"
)

type discordHTTPError struct {
	Status     int
	Detail     string
	RetryAfter time.Duration
}

func (e *discordHTTPError) Error() string { return e.Detail }
func statusIs(err error, status int) bool {
	var e *discordHTTPError
	return errors.As(err, &e) && e.Status == status
}

type calendarJob struct {
	ID, EventID                           int64
	Kind, BeforeJSON, AfterJSON, NoticeID string
	Attempts                              int
}

func (r *Reminder) calendarJobs(ctx context.Context) {
	if r.DB == nil || r.AnnounceChannelID == "" {
		return
	}
	// Preserve event ordering even when an earlier delivery is waiting for retry.
	rows, err := r.DB.QueryContext(ctx, `SELECT j.id,j.event_id,j.kind,j.before_json,j.after_json,j.notice_id,j.attempts
 FROM race_discord_jobs j WHERE j.status='pending' AND j.attempts<8 AND j.next_attempt<=?
 AND NOT EXISTS(SELECT 1 FROM race_discord_jobs old WHERE old.event_id=j.event_id AND old.id<j.id AND old.status='pending') ORDER BY j.id LIMIT 20`, time.Now().Unix())
	if err != nil {
		log.Printf("Calendar Discord queue: %v", err)
		return
	}
	jobs := []calendarJob{}
	for rows.Next() {
		var j calendarJob
		if err = rows.Scan(&j.ID, &j.EventID, &j.Kind, &j.BeforeJSON, &j.AfterJSON, &j.NoticeID, &j.Attempts); err != nil {
			break
		}
		jobs = append(jobs, j)
	}
	if rowsErr := rows.Err(); rowsErr != nil {
		err = rowsErr
	}
	rows.Close()
	if err != nil {
		log.Printf("Calendar Discord queue: %v", err)
		return
	}
	for _, j := range jobs {
		retry := time.Now().Add(time.Duration(30*(1<<min(j.Attempts, 5))) * time.Second).Unix()
		result, err := r.DB.ExecContext(ctx, `UPDATE race_discord_jobs SET attempts=attempts+1,next_attempt=? WHERE id=? AND status='pending' AND attempts=?`, retry, j.ID, j.Attempts)
		if err != nil {
			log.Printf("Calendar Discord claim: %v", err)
			continue
		}
		n, _ := result.RowsAffected()
		if n != 1 {
			continue
		}
		jobCtx, cancel := context.WithTimeout(ctx, time.Minute)
		err = r.deliverCalendar(jobCtx, j)
		cancel()
		if err != nil {
			message := err.Error()
			if len(message) > 500 {
				message = message[:500]
			}
			r.DB.ExecContext(ctx, `UPDATE race_discord_jobs SET last_error=? WHERE id=?`, message, j.ID)
			var discordErr *discordHTTPError
			if errors.As(err, &discordErr) && discordErr.RetryAfter > 0 {
				r.DB.ExecContext(ctx, `UPDATE race_discord_jobs SET next_attempt=MAX(next_attempt,?) WHERE id=?`, time.Now().Add(discordErr.RetryAfter).Unix()+1, j.ID)
			}
			log.Printf("Race %d Discord delivery: %v", j.EventID, err)
			continue
		}
		if _, err = r.DB.ExecContext(ctx, `UPDATE race_discord_jobs SET status='sent',completed_at=CURRENT_TIMESTAMP,last_error='' WHERE id=?`, j.ID); err != nil {
			log.Printf("Calendar Discord completion: %v", err)
		}
	}
}

// raceURL is a race's own page.
func raceURL(publicURL string, id int64) string {
	return publicURL + "/races/" + strconv.FormatInt(id, 10)
}

func calendarContent(event database.RaceEvent, publicURL string, deleted bool) string {
	var b strings.Builder
	heading := "Race scheduled"
	if deleted {
		heading = "Race cancelled"
	}
	fmt.Fprintf(&b, "🏁 **%s: %s** (%s)\n", heading, event.Title, gameName(event.Game))
	if deleted {
		fmt.Fprintln(&b, "This race has been removed from the calendar. Please do not use its previous start time.")
	} else {
		fmt.Fprintf(&b, "🕒 <t:%d:F> (<t:%d:R>) · shown in your own time zone\n", event.StartsAt, event.StartsAt)
	}
	fmt.Fprintf(&b, "Organized by %s", event.Organizer)
	if event.Capacity > 0 {
		fmt.Fprintf(&b, " · %d drivers max", event.Capacity)
	}
	desc := []rune(event.Description)
	if len(desc) > 400 {
		desc = append(desc[:400], '…')
	}
	if len(desc) > 0 {
		fmt.Fprintf(&b, "\n> %s", strings.ReplaceAll(string(desc), "\n", "\n> "))
	}
	fmt.Fprintf(&b, "\n\nCalendar: %s", raceURL(publicURL, event.ID))
	return b.String()
}
func messageBody(content string, roles []string) map[string]any {
	if roles == nil {
		roles = []string{}
	}
	// Discord counts UTF-16 units, not UTF-8 bytes; never split a Unicode character.
	units := 0
	var b strings.Builder
	for _, ch := range content {
		n := 1
		if ch > 0xffff {
			n = 2
		}
		if units+n > 1899 {
			b.WriteRune('…')
			break
		}
		b.WriteRune(ch)
		units += n
	}
	return map[string]any{"content": b.String(), "allowed_mentions": map[string]any{"parse": []string{}, "users": []string{}, "roles": roles}}
}
func (r *Reminder) postCalendar(ctx context.Context, channel, content, nonce string, roles []string) (string, error) {
	body := messageBody(content, roles)
	body["nonce"] = nonce
	body["enforce_nonce"] = true
	var message struct {
		ID string `json:"id"`
	}
	if err := r.call(ctx, http.MethodPost, "/channels/"+channel+"/messages", body, &message); err != nil {
		return "", err
	}
	if message.ID == "" {
		return "", fmt.Errorf("Discord did not return a message ID")
	}
	return message.ID, nil
}

// Older announcements predate message-ID storage. Locate only this bot's own
// original announcement, never another member's message or a reminder/update post.
func (r *Reminder) findAnnouncement(ctx context.Context, eventID int64) (string, error) {
	var bot struct {
		ID string `json:"id"`
	}
	if err := r.call(ctx, http.MethodGet, "/users/@me", nil, &bot); err != nil {
		return "", err
	}
	before := ""
	link := raceURL(r.PublicURL, eventID)
	oldLink := r.PublicURL + "/races#race-" + strconv.FormatInt(eventID, 10) // before races had pages
	for page := 0; page < 10; page++ {
		path := "/channels/" + r.AnnounceChannelID + "/messages?limit=100"
		if before != "" {
			path += "&before=" + url.QueryEscape(before)
		}
		var messages []struct {
			ID, Content string
			Author      struct{ ID string }
		}
		if err := r.call(ctx, http.MethodGet, path, nil, &messages); err != nil {
			return "", err
		}
		for _, m := range messages {
			if m.Author.ID != bot.ID || !(strings.Contains(m.Content, "New race scheduled:") || strings.Contains(m.Content, "Race scheduled:")) {
				continue
			}
			// Only the generated final calendar link identifies the event. Ignore links
			// a contributor may have placed inside another race's title/description.
			content := strings.TrimSpace(m.Content)
			if strings.HasSuffix(content, link) || strings.HasSuffix(content, oldLink) {
				return m.ID, nil
			}
		}
		if len(messages) < 100 {
			return "", nil
		}
		before = messages[len(messages)-1].ID
	}
	return "", nil
}
func (r *Reminder) deliverCalendar(ctx context.Context, j calendarJob) error {
	var before, after database.RaceEvent
	if err := json.Unmarshal([]byte(j.BeforeJSON), &before); err != nil {
		return err
	}
	if err := json.Unmarshal([]byte(j.AfterJSON), &after); err != nil {
		return err
	}
	event := after
	deleted := j.Kind == "deleted"
	if deleted {
		event = before
	}
	channel, messageID := r.AnnounceChannelID, ""
	err := r.DB.QueryRowContext(ctx, `SELECT channel_id,message_id FROM race_announcement_messages WHERE event_id=?`, j.EventID).Scan(&channel, &messageID)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if messageID == "" && j.Kind != "created" {
		messageID, err = r.findAnnouncement(ctx, j.EventID)
		if err != nil {
			return fmt.Errorf("locate original announcement: %w", err)
		}
	}
	content := calendarContent(event, r.PublicURL, deleted)
	if messageID != "" {
		err = r.call(ctx, http.MethodPatch, "/channels/"+channel+"/messages/"+messageID, messageBody(content, nil), nil)
		if err != nil && !statusIs(err, http.StatusNotFound) {
			return err
		}
		if statusIs(err, http.StatusNotFound) {
			messageID = ""
		}
	}
	var roles []string
	if r.AnnounceRoleID != "" {
		roles = []string{r.AnnounceRoleID}
	}
	if messageID == "" {
		posted := content
		pingRoles := []string{}
		if j.Kind == "created" {
			pingRoles = roles
			if r.AnnounceRoleID != "" {
				posted = "<@&" + r.AnnounceRoleID + "> " + posted
			}
		}
		messageID, err = r.postCalendar(ctx, channel, posted, fmt.Sprintf("r%d-o", j.ID), pingRoles)
		if err != nil {
			return err
		}
	}
	if _, err = r.DB.ExecContext(ctx, `INSERT INTO race_announcement_messages(event_id,channel_id,message_id) VALUES(?,?,?) ON CONFLICT(event_id) DO UPDATE SET channel_id=excluded.channel_id,message_id=excluded.message_id`, j.EventID, channel, messageID); err != nil {
		return err
	}
	if (j.Kind == "rescheduled" || deleted) && j.NoticeID == "" {
		notice := ""
		pingRoles := []string{}
		if deleted {
			notice = fmt.Sprintf("❌ **Race cancelled: %s** (%s)\nThe calendar entry and its signups were removed.\n%s/races", event.Title, gameName(event.Game), r.PublicURL)
		} else {
			if r.AnnounceRoleID != "" {
				notice = "<@&" + r.AnnounceRoleID + "> "
				pingRoles = roles
			}
			notice += fmt.Sprintf("⏰ **Race time changed: %s** (%s)\nPrevious start: <t:%d:F>\n**New start: <t:%d:F> (<t:%d:R>)**\nThe calendar and reminder schedule have been updated.\n%s", event.Title, gameName(event.Game), before.StartsAt, event.StartsAt, event.StartsAt, raceURL(r.PublicURL, event.ID))
		}
		noticeID, err := r.postCalendar(ctx, channel, notice, fmt.Sprintf("r%d-n", j.ID), pingRoles)
		if err != nil {
			return err
		}
		if _, err = r.DB.ExecContext(ctx, `UPDATE race_discord_jobs SET notice_id=? WHERE id=?`, noticeID, j.ID); err != nil {
			return err
		}
	}
	return r.syncScheduledEvent(ctx, event, deleted)
}
