package api

import (
	_ "embed"
	"log"
	"net/http"
	"strconv"

	"gtmodmanager/server/internal/analytics"
	"gtmodmanager/server/internal/auth"
	"gtmodmanager/server/internal/database"
)

//go:embed analytics_page.html
var analyticsPage []byte

// AnalyticsAPI serves the administrator-only analytics page and its data.
type AnalyticsAPI struct {
	Auth *AuthAPI
}

func (a *AnalyticsAPI) RegisterRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /admin/analytics", a.page)
	mux.HandleFunc("GET /api/v1/admin/analytics", a.summary)
	mux.HandleFunc("GET /api/v1/admin/downloads", a.downloads)
}

// pageAdmin returns the signed-in administrator without writing a response.
func (a *AnalyticsAPI) pageAdmin(r *http.Request) *database.User {
	cookie, err := r.Cookie(cookieName)
	if err != nil {
		return nil
	}
	user, err := database.FindSessionUser(r.Context(), a.Auth.DB, auth.HashSessionToken(cookie.Value))
	if err != nil || user.Role != "admin" {
		return nil
	}
	return user
}

func (a *AnalyticsAPI) page(w http.ResponseWriter, r *http.Request) {
	if a.pageAdmin(r) == nil {
		// Hide the page's existence from everyone but administrators.
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("X-Frame-Options", "DENY")
	w.Header().Set("Referrer-Policy", "same-origin")
	w.Write(analyticsPage)
}

// days reads an administrator's request for a number of days, answering anyone else and bad requests itself.
func (a *AnalyticsAPI) days(w http.ResponseWriter, r *http.Request) (int, bool) {
	user := a.Auth.requireSession(w, r)
	if user == nil {
		return 0, false
	}
	if user.Role != "admin" {
		fail(w, 403, "Administrator access required")
		return 0, false
	}
	raw := r.URL.Query().Get("days")
	if raw == "" {
		return 30, true
	}
	value, err := strconv.Atoi(raw)
	if err != nil || value < 1 || value > 365 {
		fail(w, 400, "days must be between 1 and 365")
		return 0, false
	}
	return value, true
}

func (a *AnalyticsAPI) summary(w http.ResponseWriter, r *http.Request) {
	days, ok := a.days(w, r)
	if !ok {
		return
	}
	s, err := analytics.BuildSummary(r.Context(), a.Auth.DB, days)
	if err != nil {
		log.Printf("Build analytics summary: %v", err)
		fail(w, 500, "Unable to load analytics")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	respond(w, 200, s)
}

func (a *AnalyticsAPI) downloads(w http.ResponseWriter, r *http.Request) {
	days, ok := a.days(w, r)
	if !ok {
		return
	}
	s, err := analytics.BuildDownloadSummary(r.Context(), a.Auth.DB, days)
	if err != nil {
		log.Printf("Build download summary: %v", err)
		fail(w, 500, "Unable to load the download log")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	respond(w, 200, s)
}
