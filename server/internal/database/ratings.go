package database

import (
	"context"
	"database/sql"
	"math"
)

// mod_ratings holds the stars people gave mods. They belong to the mod, so they stay when it gets a new version, and go
// with it when it is deleted. voter is "user:<id>" for an account of the site, or "game:<hash>" for a copy of the game, whose key
// says nothing about who plays (see api/ratings.go). No addresses are kept.
const ratingsSchema = `
	CREATE TABLE IF NOT EXISTS mod_ratings (
		mod_id INTEGER NOT NULL REFERENCES mods(id) ON DELETE CASCADE,
		voter TEXT NOT NULL,
		stars INTEGER NOT NULL CHECK(stars BETWEEN 1 AND 5),
		rated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
		PRIMARY KEY(mod_id, voter)
	) WITHOUT ROWID;
`

// "Highest rated" is not the plain average: every mod starts as if ratingPriorVotes people had given it ratingPriorStars,
// so a single 5 comes below many good votes. In catalogOrders the same is done by SQL.
const (
	ratingPriorVotes = 5
	ratingPriorStars = 3.5
	ratingOrder      = "COALESCE((SELECT (SUM(r.stars) + 17.5) / (COUNT(*) + 5) FROM mod_ratings r WHERE r.mod_id = m.id), 0)"
	ratingColumns    = "(SELECT COUNT(*) FROM mod_ratings r WHERE r.mod_id = m.id), COALESCE((SELECT SUM(r.stars) FROM mod_ratings r WHERE r.mod_id = m.id), 0)"
)

// Rating is what people think of a mod. Without votes only Votes is there, as 0.
type Rating struct {
	Stars float64 `json:"rating,omitempty"`       // the average to the nearest half star
	Votes int64   `json:"votes"`                  // how many people voted
	Score float64 `json:"rating_score,omitempty"` // what "Highest rated" sorts by
}

func newRating(votes, sum int64) Rating {
	if votes < 1 {
		return Rating{}
	}
	return Rating{
		Stars: math.Round(float64(sum)/float64(votes)*2) / 2,
		Votes: votes,
		Score: math.Round((float64(sum)+ratingPriorVotes*ratingPriorStars)/float64(votes+ratingPriorVotes)*10000) / 10000,
	}
}

// Percent is how much of a row of five stars is filled.
func (r Rating) Percent() int { return int(r.Stars * 20) }

// RatedMod finds a public mod to rate: its id and who uploaded it.
func RatedMod(ctx context.Context, db *sql.DB, game, slug string) (id, owner int64, err error) {
	err = db.QueryRowContext(ctx, `SELECT m.id, m.user_id FROM mods m WHERE m.game = ? AND m.slug = ? AND `+publicModFilter, game, slug).Scan(&id, &owner)
	return
}

// ModRating returns a mod's rating and the stars the voter gave it (0: none).
func ModRating(ctx context.Context, db *sql.DB, modID int64, voter string) (Rating, int, error) {
	var votes, sum int64
	var yours int
	err := db.QueryRowContext(ctx, `SELECT COUNT(*), COALESCE(SUM(stars), 0), COALESCE(MAX(CASE WHEN voter = ? THEN stars END), 0)
		FROM mod_ratings WHERE mod_id = ?`, voter, modID).Scan(&votes, &sum, &yours)
	return newRating(votes, sum), yours, err
}

// RateMod keeps a voter's stars for a mod, in the place of earlier ones; 0 stars takes the vote back.
func RateMod(ctx context.Context, db *sql.DB, modID int64, voter string, stars int) error {
	if stars == 0 {
		_, err := db.ExecContext(ctx, `DELETE FROM mod_ratings WHERE mod_id = ? AND voter = ?`, modID, voter)
		return err
	}
	_, err := db.ExecContext(ctx, `INSERT INTO mod_ratings(mod_id, voter, stars) VALUES(?, ?, ?)
		ON CONFLICT(mod_id, voter) DO UPDATE SET stars = excluded.stars, rated_at = CURRENT_TIMESTAMP`, modID, voter, stars)
	return err
}
