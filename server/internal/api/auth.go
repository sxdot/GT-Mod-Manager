package api

import (
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	"gtmodmanager/server/internal/auth"
	"gtmodmanager/server/internal/database"
)

const cookieName = "__Host-gtmods_session"

type AuthAPI struct {
	DB        *sql.DB
	PublicURL string
	dummyHash string
	mu        sync.Mutex
	attempts  int
	window    time.Time
}

func NewAuthAPI(db *sql.DB, publicURL string) (*AuthAPI, error) {
	hash, err := auth.HashPassword("unused-dummy-password")
	if err != nil {
		return nil, err
	}

	return &AuthAPI{
		DB:        db,
		PublicURL: strings.TrimRight(publicURL, "/"),
		dummyHash: hash,
	}, nil
}

func respond(w http.ResponseWriter, status int, data any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(data)
}

func fail(w http.ResponseWriter, status int, message string) {
	respond(w, status, map[string]string{
		"error": message,
	})
}

func (a *AuthAPI) validOrigin(r *http.Request) bool {
	origin := r.Header.Get("Origin")

	if origin != "" {
		return origin == a.PublicURL
	}

	if r.Header.Get("Sec-Fetch-Site") != "" {
		return false
	}

	return true
}

func (a *AuthAPI) allowLogin() bool {
	a.mu.Lock()
	defer a.mu.Unlock()

	now := time.Now()

	if now.Sub(a.window) >= time.Minute {
		a.window = now
		a.attempts = 0
	}

	if a.attempts >= 30 {
		return false
	}

	a.attempts++
	return true
}

func (a *AuthAPI) RegisterRoutes(mux *http.ServeMux) {
	mux.HandleFunc("POST /api/v1/auth/login", a.Login)
	mux.HandleFunc("POST /api/v1/auth/register", a.Register)
	mux.HandleFunc("POST /api/v1/auth/logout", a.Logout)
	mux.HandleFunc("GET /api/v1/auth/me", a.Me)
	mux.HandleFunc("GET /api/v1/me/submissions", a.submissions)
}

func (a *AuthAPI) Login(w http.ResponseWriter, r *http.Request) {
	contentType := strings.TrimSpace(
		strings.Split(r.Header.Get("Content-Type"), ";")[0],
	)

	if !strings.EqualFold(contentType, "application/json") {
		fail(w, 415, "Content-Type must be application/json")
		return
	}

	if !a.validOrigin(r) {
		fail(w, 403, "Invalid request origin")
		return
	}

	if !allowAuthRequest(r) {
		w.Header().Set("Retry-After", "60")
		fail(w, 429, "Too many login attempts")
		return
	}

	r.Body = http.MaxBytesReader(w, r.Body, 4096)

	var request struct {
		Identifier string `json:"identifier"`
		Password   string `json:"password"`
	}

	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()

	if err := decoder.Decode(&request); err != nil {
		fail(w, 400, "Invalid request")
		return
	}

	if err := decoder.Decode(new(any)); err != io.EOF {
		fail(w, 400, "Invalid request")
		return
	}

	request.Identifier = strings.TrimSpace(request.Identifier)

	if len(request.Identifier) == 0 ||
		len(request.Identifier) > 254 ||
		len(request.Password) == 0 ||
		len(request.Password) > 128 {
		fail(w, 400, "Invalid credentials")
		return
	}

	user, err := database.FindUser(
		r.Context(),
		a.DB,
		request.Identifier,
	)

	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			auth.VerifyPassword(request.Password, a.dummyHash)
			fail(w, 401, "Invalid credentials")
		} else {
			fail(w, 500, "Internal server error")
		}
		return
	}

	if !auth.VerifyPassword(request.Password, user.PasswordHash) {
		fail(w, 401, "Invalid credentials")
		return
	}

	token, tokenHash, err := auth.GenerateSessionToken()
	if err != nil {
		fail(w, 500, "Could not create session")
		return
	}

	expires := time.Now().Add(auth.SessionLifetime)

	if err := database.CreateSession(
		r.Context(),
		a.DB,
		user.ID,
		tokenHash,
		expires,
	); err != nil {
		fail(w, 500, "Could not create session")
		return
	}

	http.SetCookie(w, &http.Cookie{
		Name:     cookieName,
		Value:    token,
		Path:     "/",
		Expires:  expires,
		MaxAge:   int(auth.SessionLifetime.Seconds()),
		HttpOnly: true,
		Secure:   true,
		SameSite: http.SameSiteStrictMode,
	})

	respond(w, 200, map[string]any{
		"status": "ok",
		"user":   user,
	})
}

// sessionUser returns the signed-in user without writing a response, or nil.
func (a *AuthAPI) sessionUser(r *http.Request) *database.User {
	cookie, err := r.Cookie(cookieName)
	if err != nil {
		return nil
	}
	user, err := database.FindSessionUser(r.Context(), a.DB, auth.HashSessionToken(cookie.Value))
	if err != nil {
		return nil
	}
	return user
}

func (a *AuthAPI) requireSession(w http.ResponseWriter, r *http.Request) *database.User {
	cookie, err := r.Cookie(cookieName)
	if err != nil {
		fail(w, 401, "Authentication required")
		return nil
	}
	user, err := database.FindSessionUser(r.Context(), a.DB, auth.HashSessionToken(cookie.Value))
	if errors.Is(err, sql.ErrNoRows) {
		fail(w, 401, "Invalid or expired session")
		return nil
	}
	if err != nil {
		fail(w, 500, "Authentication failed")
		return nil
	}
	return user
}

func (a *AuthAPI) Me(w http.ResponseWriter, r *http.Request) {
	if user := a.requireSession(w, r); user != nil {
		respond(w, 200, user)
	}
}

func (a *AuthAPI) Logout(w http.ResponseWriter, r *http.Request) {
	if !a.validOrigin(r) {
		fail(w, 403, "Invalid request origin")
		return
	}

	cookie, err := r.Cookie(cookieName)

	if err == nil {
		if err := database.DeleteSession(
			r.Context(),
			a.DB,
			auth.HashSessionToken(cookie.Value),
		); err != nil {
			fail(w, 500, "Could not revoke session")
			return
		}
	}

	http.SetCookie(w, &http.Cookie{
		Name:     cookieName,
		Value:    "",
		Path:     "/",
		MaxAge:   -1,
		HttpOnly: true,
		Secure:   true,
		SameSite: http.SameSiteStrictMode,
	})

	respond(w, 200, map[string]string{
		"status": "logged out",
	})
}
