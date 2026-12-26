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
	"net/url"
	"strconv"
	"time"

	"gtmodmanager/server/internal/database"
)

//go:embed templates/*.html static
var assets embed.FS

// RegisterRoutes adds the website's pages. sessionUser returns who is signed in, or nil.
func RegisterRoutes(mux *http.ServeMux, db *sql.DB, sessionUser func(*http.Request) *database.User) error {
	staticFiles, err := fs.Sub(assets, "static")
	if err != nil {
		return err
	}
	// Every static file's address carries its content's hash, so browsers never mix old and new ones.
	versions := map[string]string{}
	err = fs.WalkDir(staticFiles, ".", func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		data, err := fs.ReadFile(staticFiles, path)
		versions[path] = fmt.Sprintf("%x", sha256.Sum256(data))
		return err
	})
	if err != nil {
		return err
	}
	templates, err := template.New("").Funcs(template.FuncMap{
		"asset": func(path string) (string, error) {
			if versions[path] == "" {
				return "", fmt.Errorf("no static file %s", path)
			}
			return "/static/" + path + "?v=" + versions[path], nil
		},
		"gameName":    gameName,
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
	render := func(w http.ResponseWriter, name string, page any) {
		setPageHeaders(w)
		if err := templates.ExecuteTemplate(w, name, page); err != nil {
			log.Printf("Render %s: %v", name, err)
		}
	}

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
		render(w, "specii.html", struct{ CurrentVersion string }{releaseWatcher.current()})
	})
	mux.Handle("GET /{$}", speciiPageHandler)
	mux.Handle("GET /gt4-re-specii", speciiPageHandler)
	mux.HandleFunc("GET /gt4-re-specii/online-races", func(w http.ResponseWriter, r *http.Request) {
		render(w, "specii_online.html", nil)
	})
	mux.HandleFunc("GET /gt4-re-specii/leaderboards", func(w http.ResponseWriter, r *http.Request) {
		render(w, "specii_times.html", nil)
	})

	mux.HandleFunc("GET /mod-manager", func(w http.ResponseWriter, r *http.Request) {
		page, ok := loadCatalogPage(w, r, db)
		if !ok {
			return
		}
		var err error
		if page.ModCounts, err = database.PublicModCounts(r.Context(), db); err != nil {
			log.Printf("Count public mods: %v", err)
		}
		page.AppVersion = appReleaseWatcher.current()
		render(w, "index.html", page)
	})
	// The same address's filters and list alone, for the page's script to swap in while the visitor searches.
	mux.HandleFunc("GET /mod-manager/results", func(w http.ResponseWriter, r *http.Request) {
		if page, ok := loadCatalogPage(w, r, db); ok {
			render(w, "results.html", page)
		}
	})
	accountPage := func(w http.ResponseWriter, r *http.Request, name string, user *database.User) {
		categories, err := database.Categories(r.Context(), db)
		if err != nil {
			http.Error(w, "Unable to load categories", http.StatusInternalServerError)
			return
		}
		render(w, name+".html", struct {
			Current    string
			Categories []database.Category
			Admin      bool
		}{name, categories, user.Role == "admin"})
	}
	mux.HandleFunc("GET /mod-manager/submissions", func(w http.ResponseWriter, r *http.Request) {
		user := sessionUser(r)
		if user == nil {
			w.Header().Set("Cache-Control", "no-store")
			http.Redirect(w, r, "/mod-manager?dialog=login&next="+url.QueryEscape(r.URL.RequestURI()), http.StatusSeeOther)
			return
		}
		accountPage(w, r, "submissions", user)
	})
	mux.HandleFunc("GET /admin/moderation", func(w http.ResponseWriter, r *http.Request) {
		user := sessionUser(r)
		if !user.CanModerate() {
			http.NotFound(w, r)
			return
		}
		accountPage(w, r, "moderation", user)
	})
	mux.HandleFunc("GET /mod-manager/", func(w http.ResponseWriter, r *http.Request) {
		target := url.URL{Path: "/mod-manager", RawQuery: r.URL.RawQuery}
		http.Redirect(w, r, target.String(), http.StatusPermanentRedirect)
	})

	registerJoinRoutes(mux, templates)

	mux.HandleFunc("GET /races", func(w http.ResponseWriter, r *http.Request) {
		render(w, "races.html", nil)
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
		render(w, "mod.html", struct{ Mod database.PublicMod }{mod})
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
