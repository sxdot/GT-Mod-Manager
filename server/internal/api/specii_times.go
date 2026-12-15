package api

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"time"

	"gtmodmanager/server/internal/database"
)

// SpecIITimesAPI serves the best laps of GT4 SpecII Revisited. The game cannot speak HTTPS: it sends a time to the lobby
// directory (server/gt4r-directory in the game's repository), which checks the sender's address and posts it here with Key.
type SpecIITimesAPI struct {
	Auth *AuthAPI
	Key  string // SPECII_SCORES_KEY, the directory's GT4R_SCORES_KEY; empty: no times are taken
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
}

func (a *SpecIITimesAPI) board(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	filter := database.SpecIITimeFilter{Course: q.Get("course"), Car: q.Get("car"), Drivetrain: q.Get("drivetrain"), Class: q.Get("class")}
	if (filter.Course != "" && !database.KnownSpecIICourse(filter.Course)) || (filter.Car != "" && !database.KnownSpecIICar(filter.Car)) {
		fail(w, 400, "Unknown track or car")
		return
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
		Player  string `json:"player"`
		Name    string `json:"name"`
		Disc    string `json:"disc"`
		Course  string `json:"course"`
		Car     string `json:"car"`
		TimeMS  int64  `json:"time_ms"`
		Version string `json:"version"`
	}
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&req) != nil || decoder.Decode(new(any)) != io.EOF {
		fail(w, 400, "Invalid request")
		return
	}
	name, ok := cleanText(req.Name, 16, false)
	switch {
	case !speciiPlayerID.MatchString(req.Player) || !ok || name == "" || !speciiVersion.MatchString(req.Version):
		fail(w, 400, "Invalid player or name")
		return
	case strings.EqualFold(name, "Player1"): // the name every game starts with
		fail(w, 422, "Set your name in Online battle first")
		return
	case !slices.Contains(database.SpecIIDiscs, req.Disc):
		fail(w, 422, "Only an unmodified Spec II v1.10 disc is accepted")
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
	}
	hash := sha256.Sum256([]byte(req.Player))
	saved, rank, err := database.SubmitSpecIITime(r.Context(), a.Auth.DB, database.SpecIISubmission{
		PlayerHash: hex.EncodeToString(hash[:]), Name: name, Course: req.Course, Car: req.Car, Disc: req.Disc,
		Version: req.Version, TimeMS: req.TimeMS,
	}, time.Now())
	if errors.Is(err, database.ErrSpecIIBanned) {
		fail(w, 422, "Times from this player are not accepted")
		return
	}
	if err != nil {
		log.Printf("SpecII time: %v", err)
		fail(w, 500, "Could not save the time")
		return
	}
	respond(w, 200, map[string]any{"saved": saved, "rank": rank})
}

func (a *SpecIITimesAPI) remove(w http.ResponseWriter, r *http.Request) {
	if a.Auth.PublicURL == "" || r.Header.Get("Origin") != a.Auth.PublicURL {
		fail(w, 403, "Invalid request origin")
		return
	}
	user := a.Auth.requireSession(w, r)
	if user == nil {
		return
	}
	if user.Role != "admin" {
		fail(w, 403, "Administrator access required")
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
