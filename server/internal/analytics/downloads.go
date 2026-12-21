package analytics

import (
	"context"
	"database/sql"
	"log"
	"net/http"
)

// Download is a download button the site counts clicks on: a redirect through the site to the release.
type Download struct {
	Product  string `json:"product"`  // "specii" or "mod-manager"
	Platform string `json:"platform"` // its part of the click URL
	Label    string `json:"label"`
	URL      string `json:"-"` // where the click goes
}

const (
	speciiReleases     = "https://github.com/sxdot/GT4-SpecII-Revisited/releases/latest"
	modManagerReleases = "https://github.com/sxdot/GT-Mod-Manager/releases/latest"
)

// Downloads, in the order the analytics page shows them.
var Downloads = []Download{
	{"specii", "windows", "Windows", speciiReleases},
	{"specii", "linux", "Linux", speciiReleases},
	{"specii", "android", "Android", speciiReleases},
	{"specii", "macos", "macOS", speciiReleases},
	{"specii", "windows-vr", "Windows VR", speciiReleases},
	{"specii", "oculus-vr", "Oculus VR", speciiReleases},
	{"mod-manager", "app", "GT Mod Manager app", modManagerReleases},
}

// RegisterDownloadRoutes serves the download buttons' links: each counts a person's click (not a bot's or a link
// preview's) and goes on to the release.
func RegisterDownloadRoutes(mux *http.ServeMux, db *sql.DB) {
	for _, d := range Downloads {
		path := "GET /gt4-re-specii/download/" + d.Platform
		if d.Product == "mod-manager" {
			path = "GET /mod-manager/download"
		}
		mux.HandleFunc(path, func(w http.ResponseWriter, r *http.Request) {
			if !ParseUserAgent(r.UserAgent()).Bot {
				if _, err := db.ExecContext(r.Context(), `INSERT INTO download_clicks (product, platform) VALUES (?, ?)`, d.Product, d.Platform); err != nil {
					log.Printf("Record %s %s download click: %v", d.Product, d.Platform, err)
				}
			}
			http.Redirect(w, r, d.URL, http.StatusFound)
		})
	}
}

// MigrateDownloadClicks moves the clicks of the first table, SpecII's alone (Windows, Linux and Android only), into
// download_clicks.
func MigrateDownloadClicks(ctx context.Context, db *sql.DB) error {
	var n int
	if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM sqlite_master WHERE type = 'table' AND name = 'specii_download_clicks'`).Scan(&n); err != nil || n == 0 {
		return err
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, q := range []string{
		`INSERT INTO download_clicks (clicked_at, product, platform)
			SELECT clicked_at, 'specii', platform FROM specii_download_clicks ORDER BY id`,
		`DROP TABLE specii_download_clicks`,
	} {
		if _, err := tx.ExecContext(ctx, q); err != nil {
			return err
		}
	}
	return tx.Commit()
}
