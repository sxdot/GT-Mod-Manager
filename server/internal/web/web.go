package web

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"io/fs"
	"log"
	"net/http"
	"strconv"
	"time"

	"gtmodmanager/server/internal/database"
)

//go:embed templates/*.html static
var assets embed.FS

type homePage struct {
	Categories    []database.Category
	CarMakes      []database.Make
	Collections   []database.Collection
	Catalog       []database.CatalogVersion
	CatalogError  bool
	CatalogNext   int64
	ModCounts     map[string]int
	StylesVersion string
	ScriptVersion string
	AppVersion    string
}

var specIIDownloadURLs = map[string]string{
	"windows": "https://github.com/sxdot/GT4-SpecII-Revisited/releases/latest",
	"linux":   "https://github.com/sxdot/GT4-SpecII-Revisited/releases/latest",
	"android": "https://github.com/sxdot/GT4-SpecII-Revisited/releases/latest",
}

func RegisterRoutes(mux *http.ServeMux, db *sql.DB) error {
	templates, err := template.New("").Funcs(template.FuncMap{
		"gameName": func(game string) string {
			if game == "gt3r" {
				return "GT3-Revisited"
			}
			return "GT4-Revisited"
		},
		"archiveSize": archiveSize,
		"modCount": func(n int) string {
			if n == 1 {
				return "1 Mod"
			}
			return strconv.Itoa(n) + " Mods"
		},
	}).ParseFS(assets, "templates/*.html")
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
	racesScript, err := fs.ReadFile(staticFiles, "js/races.js")
	if err != nil {
		return err
	}
	racesVersion := fmt.Sprintf("%x", sha256.Sum256(racesScript))
	speciiOnlineScript, err := fs.ReadFile(staticFiles, "js/specii-online.js")
	if err != nil {
		return err
	}
	speciiOnlineVersion := fmt.Sprintf("%x", sha256.Sum256(speciiOnlineScript))
	speciiTimesScript, err := fs.ReadFile(staticFiles, "js/specii-times.js")
	if err != nil {
		return err
	}
	speciiTimesVersion := fmt.Sprintf("%x", sha256.Sum256(speciiTimesScript))
	stylesVersion := fmt.Sprintf("%x", sha256.Sum256(styles))
	scriptVersion := fmt.Sprintf("%x", sha256.Sum256(script))
	releaseWatcher := newSpecIIReleaseWatcher()
	go releaseWatcher.run(context.Background())
	appReleaseWatcher := newReleaseWatcher(modManagerLatestReleaseURL, "Mod Manager")
	go appReleaseWatcher.run(context.Background())

	coffeeSVG, err := fs.ReadFile(staticFiles, "images/buymeacoffee.svg")
	if err != nil {
		return err
	}
	mux.Handle("GET /coffee.svg", &coffeeBadge{svg: coffeeSVG, page: "https://buymeacoffee.com/sxdot",
		client: &http.Client{Timeout: 5 * time.Second}})

	mux.Handle(
		"GET /static/",
		http.StripPrefix(
			"/static/",
			http.FileServer(http.FS(staticFiles)),
		),
	)

	mux.HandleFunc("GET /api/v1/mod-counts", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		counts, err := database.PublicModCounts(r.Context(), db)
		if err != nil {
			log.Printf("Count public mods: %v", err)
			http.Error(w, "Unable to load mod counts", http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]int{"gt3r": counts["gt3r"], "gt4r": counts["gt4r"]})
	})
	mux.HandleFunc("GET /api/v1/mod-manager/latest-release", func(w http.ResponseWriter, r *http.Request) {
		appReleaseWatcher.writeVersion(w)
	})
	mux.HandleFunc("GET /api/v1/specii/latest-release", func(w http.ResponseWriter, r *http.Request) {
		releaseWatcher.writeVersion(w)
	})

	speciiPageHandler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		setPageHeaders(w)
		page := struct{ StylesVersion, CurrentVersion string }{stylesVersion, releaseWatcher.current()}
		if err := templates.ExecuteTemplate(w, "specii.html", page); err != nil {
			log.Printf("Render GT4 SpecII Revisited page: %v", err)
		}
	})
	mux.Handle("GET /{$}", speciiPageHandler)
	mux.Handle("GET /gt4-re-specii", speciiPageHandler)

	mux.HandleFunc("GET /gt4-re-specii/online-races", func(w http.ResponseWriter, r *http.Request) {
		setPageHeaders(w)
		page := struct{ StylesVersion, ScriptVersion string }{stylesVersion, speciiOnlineVersion}
		if err := templates.ExecuteTemplate(w, "specii_online.html", page); err != nil {
			log.Printf("Render SpecII online races page: %v", err)
		}
	})

	mux.HandleFunc("GET /gt4-re-specii/leaderboards", func(w http.ResponseWriter, r *http.Request) {
		setPageHeaders(w)
		page := struct{ StylesVersion, ScriptVersion string }{stylesVersion, speciiTimesVersion}
		if err := templates.ExecuteTemplate(w, "specii_times.html", page); err != nil {
			log.Printf("Render SpecII leaderboards page: %v", err)
		}
	})

	mux.HandleFunc("GET /gt4-re-specii/download/{platform}", func(w http.ResponseWriter, r *http.Request) {
		platform := r.PathValue("platform")
		target, ok := specIIDownloadURLs[platform]
		if !ok {
			http.NotFound(w, r)
			return
		}
		if _, err := db.ExecContext(r.Context(), `INSERT INTO specii_download_clicks (platform) VALUES (?)`, platform); err != nil {
			log.Printf("Record SpecII %s download click: %v", platform, err)
		}
		http.Redirect(w, r, target, http.StatusFound)
	})

	homeHandler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		setPageHeaders(w)
		var before int64
		if raw := r.URL.Query().Get("before"); raw != "" {
			value, err := strconv.ParseInt(raw, 10, 64)
			if err != nil || value < 1 {
				http.Error(w, "Invalid catalog cursor", http.StatusBadRequest)
				return
			}
			before = value
		}
		catalog, next, err := database.Catalog(r.Context(), db, database.CatalogFilter{}, before)
		if err != nil {
			log.Printf("Load home catalog: %v", err)
		}
		categories, err := database.Categories(r.Context(), db)
		if err != nil {
			http.Error(w, "Unable to load categories", http.StatusInternalServerError)
			return
		}
		makes, err := database.CarMakes(r.Context(), db)
		if err != nil {
			log.Printf("Load makes: %v", err)
		}
		collections, err := database.Collections(r.Context(), db)
		if err != nil {
			log.Printf("Load collections: %v", err)
		}
		page := homePage{Categories: categories, CarMakes: makes, Collections: collections, Catalog: catalog, CatalogError: err != nil, CatalogNext: next,
			StylesVersion: stylesVersion, ScriptVersion: scriptVersion, AppVersion: appReleaseWatcher.current()}
		if page.ModCounts, err = database.PublicModCounts(r.Context(), db); err != nil {
			log.Printf("Count public mods: %v", err)
		}
		if err := templates.ExecuteTemplate(w, "index.html", page); err != nil {
			log.Printf("Render home page: %v", err)
		}
	})
	mux.Handle("GET /mod-manager", homeHandler)
	mux.HandleFunc("GET /mod-manager/", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/mod-manager", http.StatusPermanentRedirect)
	})

	registerJoinRoutes(mux, templates, stylesVersion)

	mux.HandleFunc("GET /races", func(w http.ResponseWriter, r *http.Request) {
		setPageHeaders(w)
		page := struct{ StylesVersion, ScriptVersion string }{stylesVersion, racesVersion}
		if err := templates.ExecuteTemplate(w, "races.html", page); err != nil {
			log.Printf("Render races page: %v", err)
		}
	})

	mux.HandleFunc("GET /mods/{game}/{slug}", func(w http.ResponseWriter, r *http.Request) {
		setPageHeaders(w)
		mod, err := database.FindPublicMod(r.Context(), db, r.PathValue("game"), r.PathValue("slug"))
		if errors.Is(err, sql.ErrNoRows) {
			http.NotFound(w, r)
			return
		}
		if err != nil {
			log.Printf("Load public mod: %v", err)
			http.Error(w, "Unable to load mod", http.StatusInternalServerError)
			return
		}
		page := struct {
			Mod           database.PublicMod
			StylesVersion string
		}{mod, stylesVersion}
		if err := templates.ExecuteTemplate(w, "mod.html", page); err != nil {
			log.Printf("Render public mod: %v", err)
		}
	})

	return nil
}

func setPageHeaders(w http.ResponseWriter) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("X-Frame-Options", "DENY")
}

func archiveSize(size int64) string {
	count := float64(size)
	for _, unit := range []string{"B", "KiB", "MiB", "GiB"} {
		if count < 1024 || unit == "GiB" {
			if unit == "B" {
				return fmt.Sprintf("%d B", size)
			}
			return fmt.Sprintf("%.1f %s", count, unit)
		}
		count /= 1024
	}
	return fmt.Sprintf("%d B", size)
}
