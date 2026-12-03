package web

import (
	"embed"
	"html/template"
	"io/fs"
	"net/http"
)

//go:embed templates/*.html static
var assets embed.FS

func RegisterRoutes(mux *http.ServeMux) error {
	templates, err := template.ParseFS(
		assets,
		"templates/*.html",
	)
	if err != nil {
		return err
	}

	staticFiles, err := fs.Sub(assets, "static")
	if err != nil {
		return err
	}

	mux.Handle(
		"GET /static/",
		http.StripPrefix(
			"/static/",
			http.FileServer(http.FS(staticFiles)),
		),
	)

	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("X-Frame-Options", "DENY")

		templates.ExecuteTemplate(w, "index.html", nil)
	})

	return nil
}
