package api

import (
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"gtmodmanager/server/internal/database"
)

// SpecIITimesAPI serves the best laps of GT4 SpecII Revisited. The game cannot speak HTTPS: it sends a time to the lobby
// directory (server/gt4r-directory in the game's repository), which checks the sender's address and posts it here with Key.
//
// What makes a time hard to make up (docs: the game's server/gt4r-directory/README.md "Best laps"):
//   - Only the directory may post (Key), and it answers only the address a time came from (its cookie).
//   - Race ticket: at the race's start the game asks the directory for one; it is signed with Key, names the player, track and
//     car, and lives a day. Its time from issue to upload must cover every lap claimed, and it is good for one time.
//   - Build signature (BuildKeys): official builds sign the upload with a key GitHub Actions builds into them; the key is in no
//     source, so a build of its own or a script cannot sign. Several keys may be accepted, to retire one that leaks.
//   - The run: every lap of it is sent; the best must be the smallest, each a sane lap of the track.
//   - Speed: a lap whose average speed no car reaches is refused; a fast one, or one far under the track's record, is held for
//     an administrator (database.SubmitSpecIITime).
//   - Disc, track and car must be Spec II v1.10's own; bans, rate limits (the directory) and removal by administrators.
type SpecIITimesAPI struct {
	Auth      *AuthAPI
	Key       string   // SPECII_SCORES_KEY, the directory's GT4R_SCORES_KEY; empty: no times are taken
	BuildKeys [][]byte // SPECII_BUILD_KEYS: the official builds' signing keys (hex, comma-separated); none: not checked
	Now       func() time.Time
}

// SpecIIBuildKeys reads SPECII_BUILD_KEYS (hex keys separated by commas; others are skipped with a warning).
func SpecIIBuildKeys(env string) [][]byte {
	var keys [][]byte
	for _, k := range strings.Split(env, ",") {
		if k = strings.TrimSpace(k); k == "" {
			continue
		}
		if b, err := hex.DecodeString(k); err == nil && len(b) >= 16 {
			keys = append(keys, b)
		} else {
			log.Printf("SPECII_BUILD_KEYS: a key that is not hex of 16 bytes or more is skipped")
		}
	}
	return keys
}

const speciiTicketLife = 24 * time.Hour

// SpecIITicket makes a race ticket as the directory does (its make_ticket): "<issued ms>.<nonce>.<mac>".
func SpecIITicket(key, player, course, car string, issued time.Time, nonce string) string {
	ms := strconv.FormatInt(issued.UnixMilli(), 10)
	return ms + "." + nonce + "." + speciiTicketMAC(key, ms, nonce, player, course, car)
}

func speciiTicketMAC(key, ms, nonce, player, course, car string) string {
	m := hmac.New(sha256.New, []byte(key))
	m.Write([]byte("specii-ticket\n" + ms + "\n" + nonce + "\n" + player + "\n" + course + "\n" + car))
	return hex.EncodeToString(m.Sum(nil)[:16])
}

var speciiTicketForm = regexp.MustCompile(`^([0-9]{10,16})\.([0-9a-f]{32})\.([0-9a-f]{32})$`)

// checkTicket: the ticket's issue time and nonce, when it is the directory's for this player, track and car.
func (a *SpecIITimesAPI) checkTicket(ticket, player, course, car string) (time.Time, string, bool) {
	m := speciiTicketForm.FindStringSubmatch(ticket)
	if m == nil || !hmac.Equal([]byte(m[3]), []byte(speciiTicketMAC(a.Key, m[1], m[2], player, course, car))) {
		return time.Time{}, "", false
	}
	ms, _ := strconv.ParseInt(m[1], 10, 64)
	return time.UnixMilli(ms), m[2], true
}

// SpecIILapSignature is what an official build signs (the game's net/time_upload.cpp lap_signature).
func SpecIILapSignature(key []byte, player, name, disc, course, car string, timeMS int64, laps []int64, version, ticket string, tune int) string {
	m := hmac.New(sha256.New, key)
	m.Write([]byte(strings.Join([]string{"specii-lap-v1", player, name, disc, course, car, strconv.FormatInt(timeMS, 10),
		database.SpecIILapList(laps), version, ticket, strconv.Itoa(tune)}, "\n")))
	return hex.EncodeToString(m.Sum(nil))
}

func (a *SpecIITimesAPI) now() time.Time {
	if a.Now != nil {
		return a.Now()
	}
	return time.Now()
}

const (
	speciiMinTimeMS = 10_000
	speciiMaxTimeMS = 60 * 60 * 1000
)

var (
	speciiPlayerID = regexp.MustCompile(`^[0-9a-f]{32}$`)
	speciiVersion  = regexp.MustCompile(`^[0-9A-Za-z.+-]{0,40}$`)
)

func (a *SpecIITimesAPI) RegisterRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/v1/specii/times", a.board)
	mux.HandleFunc("GET /api/v1/specii/times/catalog", a.catalog)
	mux.HandleFunc("POST /api/v1/specii/times", a.submit)
	mux.HandleFunc("DELETE /api/v1/admin/specii/times/{id}", a.remove)
	mux.HandleFunc("GET /api/v1/admin/specii/held", a.held)
	mux.HandleFunc("POST /api/v1/admin/specii/held/{id}/approve", a.review)
	mux.HandleFunc("DELETE /api/v1/admin/specii/held/{id}", a.review)
}

func (a *SpecIITimesAPI) board(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	filter := database.SpecIITimeFilter{Course: q.Get("course"), Car: q.Get("car"), Drivetrain: q.Get("drivetrain"), Class: q.Get("class"), Tune: q.Get("tune")}
	if filter.Tune != "" && filter.Tune != "stock" && filter.Tune != "tuned" {
		fail(w, 400, "Unknown tuning filter")
		return
	}
	// per_track: with no track, each track's this many fastest (the page's front: its top 20; the game's list: the fastest)
	if v := q.Get("per_track"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > database.SpecIITopTimes {
			fail(w, 400, "per_track must be 1 to 20")
			return
		}
		filter.PerTrack = n
	}
	if (filter.Course != "" && !database.KnownSpecIICourse(filter.Course)) || (filter.Car != "" && !database.KnownSpecIICar(filter.Car)) {
		fail(w, 400, "Unknown track or car")
		return
	}
	if user := a.Auth.sessionUser(r); user != nil && user.Role == "admin" {
		filter.Details = true
	}
	times, err := database.SpecIIBoard(r.Context(), a.Auth.DB, filter)
	if err != nil {
		log.Printf("SpecII times: %v", err)
		fail(w, 500, "Could not load times")
		return
	}
	respond(w, 200, map[string]any{"times": times})
}

func (a *SpecIITimesAPI) catalog(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "public, max-age=3600")
	json.NewEncoder(w).Encode(map[string]any{"courses": database.SpecIICourses, "cars": database.SpecIICars})
}

func (a *SpecIITimesAPI) submit(w http.ResponseWriter, r *http.Request) {
	if a.Key == "" || subtle.ConstantTimeCompare([]byte(r.Header.Get("X-SpecII-Key")), []byte(a.Key)) != 1 {
		http.NotFound(w, r)
		return
	}
	var req struct {
		Player    string  `json:"player"`
		Name      string  `json:"name"`
		Disc      string  `json:"disc"`
		Course    string  `json:"course"`
		Car       string  `json:"car"`
		TimeMS    int64   `json:"time_ms"`
		Version   string  `json:"version"`
		Laps      []int64 `json:"laps"`
		Ticket    string  `json:"ticket"`
		Signature string  `json:"signature"`
		Tune      int     `json:"tune"`
	}
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&req) != nil || decoder.Decode(new(any)) != io.EOF {
		fail(w, 400, "Invalid request")
		return
	}
	// (every refusal from here on is logged: a player's missing time can be traced in the journal)
	fail := func(w http.ResponseWriter, code int, message string) {
		log.Printf("SpecII time refused: %q on %s with %s, %d ms, version %s: %s", req.Name, req.Course, req.Car, req.TimeMS, req.Version, message)
		fail(w, code, message)
	}
	name, ok := cleanText(req.Name, 16, false)
	switch {
	case !speciiPlayerID.MatchString(req.Player) || !ok || name == "" || !speciiVersion.MatchString(req.Version):
		fail(w, 400, "Invalid player or name")
		return
	case strings.EqualFold(name, "Player1"): // the name every game starts with
		fail(w, 422, "Set your name in Online battle first")
		return
	case !database.SpecIIDisc.MatchString(req.Disc):
		fail(w, 422, "Only Spec II discs are accepted")
		return
	case !database.KnownSpecIICourse(req.Course):
		fail(w, 422, "This track has no scoreboard")
		return
	case !database.KnownSpecIICar(req.Car):
		fail(w, 422, "This car has no scoreboard")
		return
	case req.TimeMS < speciiMinTimeMS || req.TimeMS > speciiMaxTimeMS:
		fail(w, 422, "This time is out of range")
		return
	case req.Tune < 0 || req.Tune > 7:
		fail(w, 400, "Invalid tuning")
		return
	case req.Ticket == "" || len(req.Laps) == 0:
		fail(w, 422, "Update the game to upload times")
		return
	}
	issued, nonce, ok := a.checkTicket(req.Ticket, req.Player, req.Course, req.Car)
	now := a.now()
	if !ok || issued.After(now.Add(5*time.Second)) || now.Sub(issued) > speciiTicketLife {
		fail(w, 422, "This race has no valid ticket")
		return
	}
	if len(a.BuildKeys) > 0 {
		signed := false
		for _, key := range a.BuildKeys {
			want := SpecIILapSignature(key, req.Player, req.Name, req.Disc, req.Course, req.Car, req.TimeMS, req.Laps, req.Version, req.Ticket, req.Tune)
			signed = signed || hmac.Equal([]byte(want), []byte(req.Signature))
		}
		if !signed {
			fail(w, 422, "Only official builds of the game can upload times")
			return
		}
	}
	// The run: the best lap is its smallest, every lap a lap of the track, and the race lasted at least as long as its laps.
	var total, best int64
	for _, l := range req.Laps {
		if l < speciiMinTimeMS || l > speciiMaxTimeMS || len(req.Laps) > 200 {
			fail(w, 422, "This run's laps are out of range")
			return
		}
		total += l
		if best == 0 || l < best {
			best = l
		}
	}
	elapsed := now.Sub(issued).Milliseconds()
	switch {
	case best != req.TimeMS:
		fail(w, 422, "The best lap is not one of the run's laps")
		return
	case elapsed < total:
		fail(w, 422, "This run's laps take longer than the race did")
		return
	case database.SpecIILapKMH(req.Course, req.TimeMS) > database.SpecIIRejectKMH:
		fail(w, 422, "No car laps this track that fast")
		return
	}
	hash := sha256.Sum256([]byte(req.Player))
	out, err := database.SubmitSpecIITime(r.Context(), a.Auth.DB, database.SpecIISubmission{
		PlayerHash: hex.EncodeToString(hash[:]), Name: name, Course: req.Course, Car: req.Car, Disc: req.Disc,
		Version: req.Version, TimeMS: req.TimeMS, Laps: req.Laps, ElapsedMS: elapsed, Nonce: nonce, Tune: req.Tune,
	}, now)
	if errors.Is(err, database.ErrSpecIIBanned) {
		fail(w, 422, "Times from this player are not accepted")
		return
	}
	if errors.Is(err, database.ErrSpecIITicketUsed) {
		fail(w, 422, "This race's time was already uploaded")
		return
	}
	if err != nil {
		log.Printf("SpecII time: %v", err)
		fail(w, 500, "Could not save the time")
		return
	}
	if out.Held {
		log.Printf("SpecII time held for review: %s on %s with %s, %d ms (%s)", name, req.Course, req.Car, req.TimeMS, out.Reason)
	}
	respond(w, 200, map[string]any{"saved": out.Saved, "held": out.Held, "rank": out.Rank})
}

// admin: whether the request is an administrator's (answered when not); writes must come from the site's own pages.
func (a *SpecIITimesAPI) admin(w http.ResponseWriter, r *http.Request, write bool) bool {
	if write && (a.Auth.PublicURL == "" || r.Header.Get("Origin") != a.Auth.PublicURL) {
		fail(w, 403, "Invalid request origin")
		return false
	}
	user := a.Auth.requireSession(w, r)
	if user == nil {
		return false
	}
	if user.Role != "admin" {
		fail(w, 403, "Administrator access required")
		return false
	}
	return true
}

func (a *SpecIITimesAPI) held(w http.ResponseWriter, r *http.Request) {
	if !a.admin(w, r, false) {
		return
	}
	times, err := database.SpecIIHeldTimes(r.Context(), a.Auth.DB)
	if err != nil {
		log.Printf("SpecII held times: %v", err)
		fail(w, 500, "Could not load held times")
		return
	}
	respond(w, 200, map[string]any{"times": times})
}

func (a *SpecIITimesAPI) review(w http.ResponseWriter, r *http.Request) {
	if !a.admin(w, r, true) {
		return
	}
	approve := r.Method == http.MethodPost
	found, err := database.ReviewSpecIIHeldTime(r.Context(), a.Auth.DB, pathID(r, "id"), approve, r.URL.Query().Get("ban") == "1", time.Now())
	if err != nil {
		log.Printf("Review SpecII time: %v", err)
		fail(w, 500, "Could not review the time")
		return
	}
	if !found {
		fail(w, 404, "No such held time")
		return
	}
	respond(w, 200, map[string]bool{"approved": approve})
}

func (a *SpecIITimesAPI) remove(w http.ResponseWriter, r *http.Request) {
	if !a.admin(w, r, true) {
		return
	}
	removed, err := database.RemoveSpecIITime(r.Context(), a.Auth.DB, pathID(r, "id"), r.URL.Query().Get("ban") == "1", time.Now())
	if err != nil {
		log.Printf("Remove SpecII time: %v", err)
		fail(w, 500, "Could not remove the time")
		return
	}
	if !removed {
		fail(w, 404, "No such time")
		return
	}
	respond(w, 200, map[string]string{"status": "removed"})
}
