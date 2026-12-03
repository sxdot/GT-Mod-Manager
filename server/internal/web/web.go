package web

import (
	"crypto/sha256"
	"database/sql"
	"embed"
	"fmt"
	"html/template"
	"io/fs"
	"log"
	"net/http"

	"gtmodmanager/server/internal/database"
)

//go:embed templates/*.html static
var assets embed.FS

type homePage struct {
	Catalog       []database.CatalogVersion
	CatalogError  bool
	StylesVersion string
	ScriptVersion string
}

func RegisterRoutes(mux *http.ServeMux, db *sql.DB) error {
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

	styles, err := fs.ReadFile(staticFiles, "css/style.css")
	if err != nil {
		return err
	}
	script, err := fs.ReadFile(staticFiles, "js/app.js")
	if err != nil {
		return err
	}
	stylesVersion := fmt.Sprintf("%x", sha256.Sum256(styles))
	scriptVersion := fmt.Sprintf("%x", sha256.Sum256(script))

	mux.Handle(
		"GET /static/",
		http.StripPrefix(
			"/static/",
			http.FileServer(http.FS(staticFiles)),
		),
	)

	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-cache")
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("X-Frame-Options", "DENY")

		catalog, err := database.Catalog(r.Context(), db, "", "", "")
		if err != nil {
			log.Printf("Load home catalog: %v", err)
		}
		page := homePage{Catalog: catalog, CatalogError: err != nil,
			StylesVersion: stylesVersion, ScriptVersion: scriptVersion}
		if err := templates.ExecuteTemplate(w, "index.html", page); err != nil {
			log.Printf("Render home page: %v", err)
		}
	})

	return nil
}
