package web

import (
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"time"
)

// RegisterGameRoutes serves only the game document through the website recorder.
// Caddy continues serving the large JS/WASM assets directly. An empty directory disables it.
func RegisterGameRoutes(mux *http.ServeMux, directory string) error {
	if directory == "" {
		return nil
	}
	index := filepath.Join(directory, "index.html")
	info, err := os.Stat(index)
	if err != nil {
		return fmt.Errorf("game index: %w", err)
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("game index is not a regular file")
	}
	mux.HandleFunc("GET /gt3/{$}", func(w http.ResponseWriter, r *http.Request) {
		f, err := os.Open(index)
		if err != nil {
			http.Error(w, "Game page unavailable", http.StatusServiceUnavailable)
			return
		}
		defer f.Close()
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Cross-Origin-Opener-Policy", "same-origin")
		w.Header().Set("Cross-Origin-Embedder-Policy", "require-corp")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		// Zero modtime prevents conditional 304 responses from hiding repeat page visits.
		http.ServeContent(w, r, "index.html", time.Time{}, f)
	})
	mux.HandleFunc("GET /gt3/index.html", func(w http.ResponseWriter, r *http.Request) {
		target := "/gt3/"
		if r.URL.RawQuery != "" {
			target += "?" + r.URL.RawQuery
		}
		http.Redirect(w, r, target, http.StatusPermanentRedirect)
	})
	return nil
}
