package api

import (
	"crypto/subtle"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"gtmodmanager/server/internal/auth"
	"gtmodmanager/server/internal/database"
)

// RaceAPI serves the multiplayer race calendar.
type RaceAPI struct {
	Auth           *AuthAPI
	DiscordEnabled bool
	// OnCreate, when set, is called after a race is scheduled (e.g. to announce it).
	OnCreate func(database.RaceEvent)

	mu      sync.Mutex
	clients map[string]rateEntry
}

func (a *RaceAPI) RegisterRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/v1/races", a.list)
	mux.HandleFunc("GET /api/v1/races/{id}", a.detail)
	mux.HandleFunc("POST /api/v1/races", a.create)
	mux.HandleFunc("DELETE /api/v1/races/{id}", a.remove)
	mux.HandleFunc("POST /api/v1/races/{id}/signups", a.signup)
	mux.HandleFunc("DELETE /api/v1/races/{id}/signups/{signup}", a.cancel)
}

// allow limits anonymous writes to 20 per minute per client.
func (a *RaceAPI) allow(r *http.Request) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	now := time.Now()
	if a.clients == nil || len(a.clients) > 10000 {
		a.clients = make(map[string]rateEntry)
	}
	ip := clientIP(r)
	entry := a.clients[ip]
	if !now.Before(entry.reset) {
		entry = rateEntry{reset: now.Add(time.Minute)}
	}
	if entry.count >= 20 {
		return false
	}
	entry.count++
	a.clients[ip] = entry
	return true
}

func (a *RaceAPI) decode(w http.ResponseWriter, r *http.Request, into any) bool {
	contentType := strings.TrimSpace(strings.Split(r.Header.Get("Content-Type"), ";")[0])
	if !strings.EqualFold(contentType, "application/json") {
		fail(w, 415, "Content-Type must be application/json")
		return false
	}
	if !a.Auth.validOrigin(r) {
		fail(w, 403, "Invalid request origin")
		return false
	}
	r.Body = http.MaxBytesReader(w, r.Body, 8192)
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(into); err != nil || decoder.Decode(new(any)) != io.EOF {
		fail(w, 400, "Invalid request")
		return false
	}
	return true
}

func pathID(r *http.Request, name string) int64 {
	id, err := strconv.ParseInt(r.PathValue(name), 10, 64)
	if err != nil || id < 1 {
		return 0
	}
	return id
}

func (a *RaceAPI) list(w http.ResponseWriter, r *http.Request) {
	// Keep races visible for a few hours after they start.
	events, err := database.UpcomingRaces(r.Context(), a.Auth.DB, time.Now().Add(-6*time.Hour))
	if err != nil {
		fail(w, 500, "Could not load races")
		return
	}
	respond(w, 200, map[string]any{"races": events})
}

func (a *RaceAPI) detail(w http.ResponseWriter, r *http.Request) {
	event, err := database.FindRace(r.Context(), a.Auth.DB, pathID(r, "id"))
	if errors.Is(err, sql.ErrNoRows) {
		fail(w, 404, "Race not found")
		return
	}
	if err != nil {
		fail(w, 500, "Could not load the race")
		return
	}
	respond(w, 200, event)
}

func cleanText(value string, max int, multiline bool) (string, bool) {
	value = strings.TrimSpace(value)
	if !utf8.ValidString(value) || utf8.RuneCountInString(value) > max {
		return "", false
	}
	for _, c := range value {
		if unicode.IsControl(c) && !(multiline && (c == '\n' || c == '\r' || c == '\t')) {
			return "", false
		}
	}
	return value, true
}

func (a *RaceAPI) create(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Title       string `json:"title"`
		Game        string `json:"game"`
		Description string `json:"description"`
		StartsAt    string `json:"starts_at"` // local wall-clock time, 2006-01-02T15:04
		TimeZone    string `json:"timezone"`  // IANA name, e.g. Australia/Sydney
		Capacity    int    `json:"capacity"`
		// Organizer's GT Revisited server nickname, shown as "Organized by".
		Nickname string `json:"nickname"`
		// Optional: sign the organizer up as a driver under this Discord username.
		DiscordName string `json:"discord_name"`
	}
	if !a.decode(w, r, &req) {
		return
	}
	user := a.Auth.requireSession(w, r)
	if user == nil {
		return
	}
	title, ok := cleanText(req.Title, 80, false)
	if !ok || title == "" {
		fail(w, 400, "Title is required (80 characters max)")
		return
	}
	description, ok := cleanText(req.Description, 1000, true)
	if !ok {
		fail(w, 400, "Description is too long (1000 characters max)")
		return
	}
	if _, ok := database.RaceGames[req.Game]; !ok {
		fail(w, 400, "Choose GT3, GT4 or GT4 SpecII")
		return
	}
	if req.TimeZone == "" || len(req.TimeZone) > 64 || strings.EqualFold(req.TimeZone, "Local") {
		fail(w, 400, "Choose a time zone")
		return
	}
	location, err := time.LoadLocation(req.TimeZone)
	if err != nil {
		fail(w, 400, "Unknown time zone")
		return
	}
	start, err := time.ParseInLocation("2006-01-02T15:04", req.StartsAt, location)
	if err != nil || start.Before(time.Now()) || start.After(time.Now().AddDate(1, 0, 0)) {
		fail(w, 400, "Start time must be in the next year")
		return
	}
	if req.Capacity < 0 || req.Capacity > 64 {
		fail(w, 400, "Driver limit must be between 0 and 64")
		return
	}
	var count int
	if err := a.Auth.DB.QueryRowContext(r.Context(), `
		SELECT COUNT(*) FROM race_events WHERE user_id = ? AND starts_at > ?`,
		user.ID, time.Now().Unix()).Scan(&count); err != nil {
		fail(w, 500, "Could not create race")
		return
	}
	if count >= 50 {
		fail(w, 429, "You already have 50 upcoming races")
		return
	}
	join := strings.TrimSpace(req.DiscordName) != ""
	username := strings.ToLower(strings.TrimPrefix(strings.TrimSpace(req.DiscordName), "@"))
	nickname := strings.TrimSpace(req.Nickname)
	if join && !ValidDiscordUsername(username) {
		fail(w, 400, "Enter your Discord username (2-32 characters: letters, numbers, _ and .)")
		return
	}
	if !ValidDiscordName(nickname) {
		fail(w, 400, "Enter your GT Revisited server nickname (2-32 characters, no @, #, : or <>)")
		return
	}
	tx, err := a.Auth.DB.BeginTx(r.Context(), nil)
	if err != nil {
		fail(w, 500, "Could not create race")
		return
	}
	defer tx.Rollback()
	result, err := tx.ExecContext(r.Context(), `
		INSERT INTO race_events (user_id, organizer_name, title, game, description, starts_at, timezone, capacity)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)`, user.ID, nickname, title, req.Game, description, start.Unix(), location.String(), req.Capacity)
	if err != nil {
		fail(w, 500, "Could not create race")
		return
	}
	id, _ := result.LastInsertId()
	response := map[string]any{"id": id}
	if join {
		token, tokenHash, err := auth.GenerateSessionToken()
		if err != nil {
			fail(w, 500, "Could not create race")
			return
		}
		signup, err := tx.ExecContext(r.Context(), `
			INSERT INTO race_signups (event_id, discord_name, nickname, cancel_hash) VALUES (?, ?, ?, ?)`,
			id, username, nickname, tokenHash)
		if err != nil {
			fail(w, 500, "Could not create race")
			return
		}
		signupID, _ := signup.LastInsertId()
		response["signup"] = map[string]any{"id": signupID, "discord_name": username,
			"nickname": nickname, "cancel_token": token}
	}
	if a.DiscordEnabled {
		if err := database.QueueRaceDiscord(tx, "created", database.RaceEvent{}, database.RaceEvent{ID: id, UserID: user.ID, Organizer: nickname, Title: title, Game: req.Game, Description: description, StartsAt: start.Unix(), TimeZone: location.String(), Capacity: req.Capacity}); err != nil {
			fail(w, 500, "Could not queue race announcement")
			return
		}
		response["discord_queued"] = true
	}
	if err := tx.Commit(); err != nil {
		fail(w, 500, "Could not create race")
		return
	}
	if a.OnCreate != nil {
		a.OnCreate(database.RaceEvent{ID: id, UserID: user.ID, Organizer: nickname, Title: title,
			Game: req.Game, Description: description, StartsAt: start.Unix(),
			TimeZone: location.String(), Capacity: req.Capacity})
	}
	respond(w, 201, response)
}

func (a *RaceAPI) remove(w http.ResponseWriter, r *http.Request) {
	if !a.Auth.validOrigin(r) {
		fail(w, 403, "Invalid request origin")
		return
	}
	id := pathID(r, "id")
	user := a.Auth.requireSession(w, r)
	if user == nil {
		return
	}
	tx, err := a.Auth.DB.BeginTx(r.Context(), nil)
	if err != nil {
		fail(w, 500, "Could not delete race")
		return
	}
	defer tx.Rollback()
	before, err := getCMSEvent(r.Context(), tx, id)
	if errors.Is(err, sql.ErrNoRows) {
		fail(w, 404, "Race not found")
		return
	}
	if err != nil {
		fail(w, 500, "Could not delete race")
		return
	}
	if before.OwnerID != user.ID && user.Role != "admin" {
		fail(w, 403, "Only the organizer can delete this race")
		return
	}
	if _, err = tx.ExecContext(r.Context(), `DELETE FROM race_events WHERE id=?`, id); err == nil && a.DiscordEnabled {
		err = database.QueueRaceDiscord(tx, "deleted", before.raceEvent(), database.RaceEvent{})
	}
	if err == nil {
		err = tx.Commit()
	}
	if err != nil {
		fail(w, 500, "Could not delete race")
		return
	}
	respond(w, 200, map[string]any{"status": "deleted", "discord_queued": a.DiscordEnabled})
}

// ValidDiscordUsername accepts current-style Discord usernames: 2-32 characters of
// lowercase letters, digits, underscores and periods, without two periods in a row.
func ValidDiscordUsername(name string) bool {
	if len(name) < 2 || len(name) > 32 || strings.Contains(name, "..") {
		return false
	}
	for _, c := range name {
		if !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '_' || c == '.') {
			return false
		}
	}
	return true
}

// ValidDiscordName accepts Discord usernames and display names without mention syntax.
func ValidDiscordName(name string) bool {
	if n := utf8.RuneCountInString(name); n < 2 || n > 32 {
		return false
	}
	lower := strings.ToLower(name)
	if lower == "everyone" || lower == "here" {
		return false
	}
	for _, c := range name {
		if unicode.IsControl(c) || strings.ContainsRune("@#:<>`*|~\\", c) {
			return false
		}
	}
	return true
}

func (a *RaceAPI) signup(w http.ResponseWriter, r *http.Request) {
	var req struct {
		DiscordName string `json:"discord_name"`
		Nickname    string `json:"nickname"`
	}
	if !a.decode(w, r, &req) {
		return
	}
	if !a.allow(r) {
		w.Header().Set("Retry-After", "60")
		fail(w, 429, "Too many requests, try again in a minute")
		return
	}
	name := strings.ToLower(strings.TrimPrefix(strings.TrimSpace(req.DiscordName), "@"))
	if !ValidDiscordUsername(name) {
		fail(w, 400, "Enter your Discord username (2-32 characters: letters, numbers, _ and .)")
		return
	}
	nickname := strings.TrimSpace(req.Nickname)
	if !ValidDiscordName(nickname) {
		fail(w, 400, "Enter your GT Revisited server nickname (2-32 characters, no @, #, : or <>)")
		return
	}
	id := pathID(r, "id")
	ctx := r.Context()
	tx, err := a.Auth.DB.BeginTx(ctx, nil)
	if err != nil {
		fail(w, 500, "Could not sign up")
		return
	}
	defer tx.Rollback()
	var startsAt int64
	var capacity, taken int
	err = tx.QueryRowContext(ctx, `
		SELECT e.starts_at, e.capacity, (SELECT COUNT(*) FROM race_signups s WHERE s.event_id = e.id)
		FROM race_events e WHERE e.id = ?`, id).Scan(&startsAt, &capacity, &taken)
	if errors.Is(err, sql.ErrNoRows) {
		fail(w, 404, "Race not found")
		return
	}
	if err != nil {
		fail(w, 500, "Could not sign up")
		return
	}
	if startsAt <= time.Now().Unix() {
		fail(w, 409, "This race has already started")
		return
	}
	if capacity > 0 && taken >= capacity {
		fail(w, 409, "This race is full")
		return
	}
	token, tokenHash, err := auth.GenerateSessionToken()
	if err != nil {
		fail(w, 500, "Could not sign up")
		return
	}
	result, err := tx.ExecContext(ctx, `
		INSERT INTO race_signups (event_id, discord_name, nickname, cancel_hash) VALUES (?, ?, ?, ?)
		ON CONFLICT(event_id, discord_name) DO NOTHING`, id, name, nickname, tokenHash)
	if err != nil {
		fail(w, 500, "Could not sign up")
		return
	}
	if n, _ := result.RowsAffected(); n == 0 {
		fail(w, 409, "That Discord username is already signed up")
		return
	}
	signupID, _ := result.LastInsertId()
	if err := tx.Commit(); err != nil {
		fail(w, 500, "Could not sign up")
		return
	}
	respond(w, 201, map[string]any{"id": signupID, "discord_name": name, "nickname": nickname, "cancel_token": token})
}

func (a *RaceAPI) cancel(w http.ResponseWriter, r *http.Request) {
	if !a.Auth.validOrigin(r) {
		fail(w, 403, "Invalid request origin")
		return
	}
	if !a.allow(r) {
		w.Header().Set("Retry-After", "60")
		fail(w, 429, "Too many requests, try again in a minute")
		return
	}
	eventID, signupID := pathID(r, "id"), pathID(r, "signup")
	var cancelHash string
	var owner int64
	err := a.Auth.DB.QueryRowContext(r.Context(), `
		SELECT s.cancel_hash, e.user_id FROM race_signups s JOIN race_events e ON e.id = s.event_id
		WHERE s.id = ? AND s.event_id = ?`, signupID, eventID).Scan(&cancelHash, &owner)
	if errors.Is(err, sql.ErrNoRows) {
		fail(w, 404, "Signup not found")
		return
	}
	if err != nil {
		fail(w, 500, "Could not cancel signup")
		return
	}
	allowed := false
	if token := r.Header.Get("X-Cancel-Token"); token != "" {
		allowed = subtle.ConstantTimeCompare([]byte(auth.HashSessionToken(token)), []byte(cancelHash)) == 1
	} else if user := a.Auth.requireSession(w, r); user != nil {
		allowed = user.ID == owner || user.Role == "admin"
	} else {
		return
	}
	if !allowed {
		fail(w, 403, "You cannot remove this signup")
		return
	}
	if _, err := a.Auth.DB.ExecContext(r.Context(), `DELETE FROM race_signups WHERE id = ?`, signupID); err != nil {
		fail(w, 500, "Could not cancel signup")
		return
	}
	respond(w, 200, map[string]string{"status": "cancelled"})
}
