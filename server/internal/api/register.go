package api

import (
	"encoding/json"
	"io"
	"net/http"
	"net/mail"
	"os"
	"regexp"
	"strings"

	"gtmodmanager/server/internal/auth"
	"gtmodmanager/server/internal/database"
)

var usernamePattern = regexp.MustCompile(
	`^[a-zA-Z0-9_-]{3,32}$`,
)

func (a *AuthAPI) Register(w http.ResponseWriter, r *http.Request) {
	contentType := strings.TrimSpace(
		strings.Split(r.Header.Get("Content-Type"), ";")[0],
	)

	if !strings.EqualFold(contentType, "application/json") {
		fail(w, 415, "Content-Type must be application/json")
		return
	}

	if os.Getenv("ALLOW_REGISTRATION") != "true" {
		fail(w, 403, "Registration is currently disabled")
		return
	}

	if !a.validOrigin(r) {
		fail(w, 403, "Invalid request origin")
		return
	}

	if !allowAuthRequest(r) {
		w.Header().Set("Retry-After", "60")
		fail(w, 429, "Too many requests. Try again later.")
		return
	}

	r.Body = http.MaxBytesReader(w, r.Body, 4096)

	var request struct {
		Username string `json:"username"`
		Email    string `json:"email"`
		Password string `json:"password"`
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

	request.Username = strings.TrimSpace(request.Username)
	request.Email = strings.ToLower(strings.TrimSpace(request.Email))

	if !usernamePattern.MatchString(request.Username) {
		fail(w, 400, "Username must contain 3-32 letters, numbers, underscores or hyphens")
		return
	}

	address, err := mail.ParseAddress(request.Email)

	if err != nil || address.Address != request.Email ||
		len(request.Email) > 254 {
		fail(w, 400, "Invalid email address")
		return
	}

	if len(request.Password) < 12 || len(request.Password) > 128 {
		fail(w, 400, "Password must be between 12 and 128 bytes")
		return
	}

	hash, err := auth.HashPassword(request.Password)
	if err != nil {
		fail(w, 500, "Unable to process registration")
		return
	}

	_, err = database.CreateUser(
		r.Context(),
		a.DB,
		request.Username,
		request.Email,
		hash,
		"contributor",
	)

	if err != nil {
		fail(w, 409, "Unable to create account. Username or email may already be registered.")
		return
	}

	respond(w, 201, map[string]string{
		"status":  "ok",
		"message": "Account created. You may now sign in.",
	})
}
