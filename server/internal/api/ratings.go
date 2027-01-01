package api

import (
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"gtmodmanager/server/internal/database"
)

// RatingAPI takes the stars people give mods: one vote a person and mod, which they can change or take back.
//
// On the site a person is an account. A player in the game has none, so the game votes with a key: 64 hex digits it makes
// from a random secret of its own and the mod's name. The key differs from mod to mod, so the site cannot tell which votes are the
// same player's, and it is stored hashed. Keys cost nothing to make up, and accounts little, so an address may only bring
// a few voters to each mod (voteLimiter); addresses are kept in memory alone.
type RatingAPI struct {
	Auth  *AuthAPI
	limit voteLimiter
}

func (a *RatingAPI) RegisterRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/v1/mods/{game}/{slug}/rating", a.show)
	mux.HandleFunc("POST /api/v1/mods/{game}/{slug}/rating", a.rate)
}

type ratingAnswer struct {
	database.Rating
	Yours int  `json:"yours"` // 0: no vote
	Own   bool `json:"own"`   // the signed-in visitor's own mod, which they cannot rate
}

func accountVoter(user *database.User) string { return "user:" + strconv.FormatInt(user.ID, 10) }

// find answers the request itself when it returns false.
func (a *RatingAPI) find(w http.ResponseWriter, r *http.Request) (mod, owner int64, ok bool) {
	mod, owner, err := database.RatedMod(r.Context(), a.Auth.DB, r.PathValue("game"), r.PathValue("slug"))
	if errors.Is(err, sql.ErrNoRows) {
		fail(w, 404, "Mod not found")
		return 0, 0, false
	}
	if err != nil {
		log.Printf("Look up rated mod: %v", err)
		fail(w, 500, "Could not load the rating")
		return 0, 0, false
	}
	return mod, owner, true
}

func (a *RatingAPI) answer(w http.ResponseWriter, r *http.Request, mod int64, voter string, own bool) {
	rating, yours, err := database.ModRating(r.Context(), a.Auth.DB, mod, voter)
	if err != nil {
		log.Printf("Load rating of mod %d: %v", mod, err)
		fail(w, 500, "Could not load the rating")
		return
	}
	respond(w, 200, ratingAnswer{Rating: rating, Yours: yours, Own: own})
}

func (a *RatingAPI) show(w http.ResponseWriter, r *http.Request) {
	mod, owner, ok := a.find(w, r)
	if !ok {
		return
	}
	voter, own := "", false
	if user := a.Auth.SessionUser(r); user != nil {
		voter, own = accountVoter(user), user.ID == owner
	}
	a.answer(w, r, mod, voter, own)
}

var voterKey = regexp.MustCompile(`^[0-9a-f]{64}$`)

func (a *RatingAPI) rate(w http.ResponseWriter, r *http.Request) {
	// (a page of another site cannot send this type without the browser asking first)
	if !strings.EqualFold(strings.TrimSpace(strings.Split(r.Header.Get("Content-Type"), ";")[0]), "application/json") {
		fail(w, 415, "Content-Type must be application/json")
		return
	}
	if !a.Auth.validOrigin(r) {
		fail(w, 403, "Invalid request origin")
		return
	}
	var request struct {
		Stars *int   `json:"stars"` // 1 to 5; 0 takes the vote back
		Voter string `json:"voter"` // the game's key; without one the vote is the signed-in account's
	}
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1024))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&request) != nil || decoder.Decode(new(any)) != io.EOF || request.Stars == nil || *request.Stars < 0 || *request.Stars > 5 {
		fail(w, 400, "Give 1 to 5 stars")
		return
	}
	var user *database.User
	var voter string
	if request.Voter != "" {
		if !voterKey.MatchString(request.Voter) || r.Header.Get("Origin") != "" {
			fail(w, 400, "Invalid voter")
			return
		}
		hash := sha256.Sum256([]byte(request.Voter))
		voter = "game:" + hex.EncodeToString(hash[:])
	} else {
		if user = a.Auth.requireSession(w, r); user == nil {
			return
		}
		voter = accountVoter(user)
	}
	mod, owner, ok := a.find(w, r)
	if !ok {
		return
	}
	if user != nil && user.ID == owner {
		fail(w, 403, "You cannot rate your own mod")
		return
	}
	_, before, err := database.ModRating(r.Context(), a.Auth.DB, mod, voter)
	if err != nil {
		log.Printf("Load vote for mod %d: %v", mod, err)
		fail(w, 500, "Could not save the rating")
		return
	}
	if why := a.limit.allow(addressKey(r), mod, voter, before != 0 || *request.Stars == 0); why != "" {
		w.Header().Set("Retry-After", "3600")
		fail(w, 429, why)
		return
	}
	if err := database.RateMod(r.Context(), a.Auth.DB, mod, voter, *request.Stars); err != nil {
		log.Printf("Rate mod %d: %v", mod, err)
		fail(w, 500, "Could not save the rating")
		return
	}
	a.answer(w, r, mod, voter, false)
}

const (
	votersPerAddress = 3                   // new voters an address may bring to one mod: a household
	voterMemory      = 30 * 24 * time.Hour // for how long they count
	votesPerHour     = 60                  // of an address, changes too
	voteAddresses    = 20000               // remembered at most; the limits start over past it
)

type addressVotes struct {
	hour   time.Time
	count  int
	last   time.Time
	voters map[int64]map[string]time.Time // by mod
}

// voteLimiter keeps one address from voting a mod up or down with many keys or accounts.
type voteLimiter struct {
	mu        sync.Mutex
	addresses map[string]*addressVotes
	cleaned   time.Time
	now       func() time.Time // nil: time.Now
}

// allow notes the vote and returns "", or says why it is refused. known: the voter has a vote for the mod already, or only
// takes one back.
func (l *voteLimiter) allow(address string, mod int64, voter string, known bool) string {
	now := time.Now()
	if l.now != nil {
		now = l.now()
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if now.Sub(l.cleaned) > time.Hour {
		l.cleaned = now
		for key, a := range l.addresses {
			if now.Sub(a.last) > voterMemory {
				delete(l.addresses, key)
			}
		}
	}
	if l.addresses == nil || len(l.addresses) > voteAddresses {
		l.addresses = make(map[string]*addressVotes)
	}
	a := l.addresses[address]
	if a == nil {
		a = &addressVotes{voters: make(map[int64]map[string]time.Time)}
		l.addresses[address] = a
	}
	if now.Sub(a.hour) >= time.Hour {
		a.hour, a.count = now, 0
	}
	if a.count >= votesPerHour {
		return "Too many ratings from your connection. Try again in an hour"
	}
	a.count++
	a.last = now
	if known {
		return ""
	}
	voters := a.voters[mod]
	for v, at := range voters {
		if now.Sub(at) > voterMemory {
			delete(voters, v)
		}
	}
	if _, again := voters[voter]; !again && len(voters) >= votersPerAddress {
		return "This mod already has several ratings from your connection"
	}
	if voters == nil {
		voters = make(map[string]time.Time)
		a.voters[mod] = voters
	}
	voters[voter] = now
	return ""
}
