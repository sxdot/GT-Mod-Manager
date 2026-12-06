package discord

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"log"
	"net/http"
	"strings"
	"time"
)

type interestedUser struct {
	Username, Nickname string
}

// interestedUsers lists everyone marked Interested in a Discord server event.
func (r *Reminder) interestedUsers(ctx context.Context, guild, id string) ([]interestedUser, error) {
	var users []interestedUser
	after := ""
	for page := 0; page < 20; page++ {
		path := "/guilds/" + guild + "/scheduled-events/" + id + "/users?limit=100&with_member=true"
		if after != "" {
			path += "&after=" + after
		}
		var batch []struct {
			User struct {
				ID         string `json:"id"`
				Username   string `json:"username"`
				GlobalName string `json:"global_name"`
				Bot        bool   `json:"bot"`
			} `json:"user"`
			Member *struct {
				Nick string `json:"nick"`
			} `json:"member"`
		}
		if err := r.call(ctx, http.MethodGet, path, nil, &batch); err != nil {
			return nil, err
		}
		for _, b := range batch {
			if b.User.Bot || b.User.Username == "" {
				continue
			}
			nick := b.User.GlobalName
			if b.Member != nil && b.Member.Nick != "" {
				nick = b.Member.Nick
			}
			if nick == "" {
				nick = b.User.Username
			}
			users = append(users, interestedUser{Username: b.User.Username, Nickname: truncateRunes(nick, 40)})
			after = b.User.ID
		}
		if len(batch) < 100 {
			return users, nil
		}
	}
	return users, nil
}

// syncInterested signs up everyone Interested in an upcoming race's Discord event, while the
// race has room, and takes off signups the bot added for people no longer Interested.
// Signups made on the site are never removed.
func (r *Reminder) syncInterested(ctx context.Context) {
	if r.GuildID == "" {
		return
	}
	rows, err := r.DB.QueryContext(ctx, `SELECT s.event_id,s.guild_id,s.scheduled_id,e.capacity FROM race_scheduled_events s
 JOIN race_events e ON e.id=s.event_id WHERE e.starts_at>?`, time.Now().Unix())
	if err != nil {
		log.Printf("Discord Interested sync: %v", err)
		return
	}
	type race struct {
		id        int64
		guild, ev string
		capacity  int
	}
	var races []race
	for rows.Next() {
		var x race
		if rows.Scan(&x.id, &x.guild, &x.ev, &x.capacity) == nil {
			races = append(races, x)
		}
	}
	rows.Close()
	for _, x := range races {
		users, err := r.interestedUsers(ctx, x.guild, x.ev)
		if err != nil {
			log.Printf("Race %d: Discord Interested list: %v", x.id, err)
			if retryable(err) {
				return
			}
			continue
		}
		if err := r.applyInterested(ctx, x.id, x.capacity, users); err != nil {
			log.Printf("Race %d: Interested signups: %v", x.id, err)
		}
	}
}

func (r *Reminder) applyInterested(ctx context.Context, eventID int64, capacity int, users []interestedUser) error {
	tx, err := r.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	interested := map[string]bool{}
	for _, u := range users {
		interested[strings.ToLower(u.Username)] = true
	}
	rows, err := tx.QueryContext(ctx, `SELECT id,discord_name FROM race_signups WHERE event_id=? AND discord_interest=1`, eventID)
	if err != nil {
		return err
	}
	var gone []int64
	for rows.Next() {
		var id int64
		var name string
		if rows.Scan(&id, &name) == nil && !interested[strings.ToLower(name)] {
			gone = append(gone, id)
		}
	}
	rows.Close()
	for _, id := range gone {
		if _, err = tx.ExecContext(ctx, `DELETE FROM race_signups WHERE id=?`, id); err != nil {
			return err
		}
	}
	added := 0
	for _, u := range users {
		var taken int
		if err = tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM race_signups WHERE event_id=?`, eventID).Scan(&taken); err != nil {
			return err
		}
		if capacity > 0 && taken >= capacity {
			break
		}
		// Nobody can cancel with this hash; the organizer or an admin can still remove the signup.
		secret := make([]byte, 32)
		rand.Read(secret)
		result, err := tx.ExecContext(ctx, `INSERT INTO race_signups(event_id,discord_name,nickname,cancel_hash,discord_interest) VALUES(?,?,?,?,1)
 ON CONFLICT(event_id,discord_name) DO NOTHING`, eventID, u.Username, u.Nickname, "discord-interest:"+hex.EncodeToString(secret))
		if err != nil {
			return err
		}
		if n, _ := result.RowsAffected(); n == 1 {
			added++
		}
	}
	if err = tx.Commit(); err != nil {
		return err
	}
	if added > 0 || len(gone) > 0 {
		log.Printf("Race %d: %d signed up from Discord Interested, %d removed", eventID, added, len(gone))
	}
	return nil
}
