package web

import (
	"html/template"
	"log"
	"net/http"
	"net/url"
	"strings"
)

// The games' session codes (GT3 Revisited's net/rendezvous.cpp): 8 symbols without look-alikes.
const joinCodeAlphabet = "23456789ABCDEFGHJKMNPQRSTUVWXYZ"

var joinGames = map[string]string{"gt3r": "GT3 Revisited", "gt4r": "GT4 Revisited"}

// joinTarget checks a /join/{game}/{code}?server= request and returns the game's own link
// (<game>://join/ABCD-2345[?server=host:port]), the game's name and the code as shown. ok is false for
// anything that is not a session of a known game.
func joinTarget(game, code, server string) (link, name, shown string, ok bool) {
	game = strings.ToLower(game)
	name, ok = joinGames[game]
	if !ok {
		return "", "", "", false
	}
	c := strings.ToUpper(strings.NewReplacer("-", "", " ", "").Replace(code))
	if len(c) != 8 {
		return "", "", "", false
	}
	for _, r := range c {
		if !strings.ContainsRune(joinCodeAlphabet, r) {
			return "", "", "", false
		}
	}
	shown = c[:4] + "-" + c[4:]
	link = game + "://join/" + shown
	if server != "" {
		if len(server) > 255 {
			return "", "", "", false
		}
		for _, r := range server {
			if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || strings.ContainsRune(".-:[]_", r)) {
				return "", "", "", false
			}
		}
		link += "?server=" + url.QueryEscape(server)
	}
	return link, name, shown, true
}

// androidJoinLink is a game link in Chrome's intent:// form (gt4r://join/X -> intent://join/X#Intent;scheme=gt4r;end):
// Chrome on Android opens a custom scheme only from a tap, an intent:// link also from the page's redirect.
func androidJoinLink(link string) string {
	scheme, rest, ok := strings.Cut(link, "://")
	if !ok {
		return link
	}
	return "intent://" + rest + "#Intent;scheme=" + scheme + ";end"
}

// registerJoinRoutes serves https://gtmods.site/join/<game>/<code>: Discord's link buttons open only https
// addresses, so the bot links here and the page hands the browser the game's own join link.
func registerJoinRoutes(mux *http.ServeMux, templates *template.Template, stylesVersion string) {
	mux.HandleFunc("GET /join/{game}/{code}", func(w http.ResponseWriter, r *http.Request) {
		link, name, code, ok := joinTarget(r.PathValue("game"), r.PathValue("code"), r.URL.Query().Get("server"))
		if !ok {
			http.NotFound(w, r)
			return
		}
		setPageHeaders(w)
		w.Header().Set("Referrer-Policy", "no-referrer")
		page := struct {
			StylesVersion, Name, Code string
			Link, AndroidLink         template.URL // (checked above: schemes html/template does not know)
		}{stylesVersion, name, code, template.URL(link), template.URL(androidJoinLink(link))}
		if err := templates.ExecuteTemplate(w, "join.html", page); err != nil {
			log.Printf("Render join page: %v", err)
		}
	})
}
