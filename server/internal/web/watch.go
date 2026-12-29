package web

import (
	"html/template"
	"net/http"
	"os"
	"path/filepath"

	"gtmodmanager/server/internal/analytics"
	"gtmodmanager/server/internal/database"
	"gtmodmanager/server/internal/watch"
)

// watchRelay is the relay server as the players' games know it.
const watchRelay = "relay.gtmods.site"

// registerWatchRoutes adds the live map of an online race and its feed. WATCH_RELAY (host:port) is where this server
// reaches the relay; the tracks' maps it learns are kept in DATA_DIR/watch-lines.
func registerWatchRoutes(mux *http.ServeMux, render func(http.ResponseWriter, string, any), version func() string) {
	relay := os.Getenv("WATCH_RELAY")
	if relay == "" {
		relay = watchRelay + ":47631"
	}
	dir := os.Getenv("DATA_DIR")
	if dir == "" {
		dir = "/var/lib/gt-mod-repo"
	}
	watch.NewHub(relay, filepath.Join(dir, "watch-lines"), version, analytics.ClientIP,
		watch.Names{Car: database.SpecIICarName, Course: database.SpecIICourseInfo}).RegisterRoutes(mux)

	mux.HandleFunc("GET /gt4-re-specii/watch/{code}", func(w http.ResponseWriter, r *http.Request) {
		code := watch.Code(r.PathValue("code"))
		if code == "" {
			http.NotFound(w, r)
			return
		}
		render(w, "specii_watch.html", struct {
			Current, Code string
			Link          template.URL // (made of a checked code: a scheme html/template does not know)
		}{"online", code, template.URL("gt4specii://join/" + code + "?server=" + watchRelay + "&watch=1")})
	})
}
