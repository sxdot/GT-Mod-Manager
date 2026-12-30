package watch

import (
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"
)

// The relay takes 8 spectators from one address, and the site is one for each race it shows.
const (
	maxRaces      = 7
	maxBrowsers   = 300
	maxPerAddress = 6
	keepAlive     = 15 * time.Second
	writeWithin   = 10 * time.Second
)

// Names tells what the disc's labels are called: "" for one it does not have.
type Names struct {
	Car    func(label string) string
	Course func(label string) (name string, lengthM float64)
}

// Hub is the site's side of every race looked at.
type Hub struct {
	relay    string
	dir      string // where the tracks' lines are kept
	version  func() string
	clientIP func(*http.Request) string
	names    Names

	mu         sync.Mutex
	races      map[string]*race
	raw        map[rawKey]*rawRace // the games' own (raw.go)
	browsers   int
	perAddress map[string]int
}

func NewHub(relay, dir string, version func() string, clientIP func(*http.Request) string, names Names) *Hub {
	return &Hub{relay: relay, dir: dir, version: version, clientIP: clientIP, names: names,
		races: map[string]*race{}, raw: map[rawKey]*rawRace{}, perAddress: map[string]int{}}
}

const codeAlphabet = "23456789ABCDEFGHJKMNPQRSTUVWXYZ"

// Code tidies a lobby's code; "" when it is none.
func Code(s string) string {
	s = strings.ToUpper(strings.NewReplacer("-", "", " ", "").Replace(s))
	if len(s) != 8 {
		return ""
	}
	for _, c := range s {
		if !strings.ContainsRune(codeAlphabet, c) {
			return ""
		}
	}
	return s
}

func (h *Hub) remove(r *race) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.races[r.code] == r {
		delete(h.races, r.code)
	}
}

func (h *Hub) enter(address string) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.browsers >= maxBrowsers || h.perAddress[address] >= maxPerAddress {
		return false
	}
	h.browsers++
	h.perAddress[address]++
	return true
}

func (h *Hub) exit(address string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.browsers--
	if h.perAddress[address]--; h.perAddress[address] <= 0 {
		delete(h.perAddress, address)
	}
}

// watch joins a browser to a lobby's race, beginning it when nobody looks at it yet. nil: too many races already.
func (h *Hub) watch(code string) (*race, *browser) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if r := h.races[code]; r != nil {
		if b, ok := r.join(); ok {
			return r, b
		}
	} else if len(h.races)+len(h.raw) >= maxRaces {
		return nil, nil
	}
	r := &race{hub: h, code: code, browsers: map[*browser]bool{}}
	b, _ := r.join()
	h.races[code] = r
	go r.run()
	return r, b
}

// RegisterRoutes adds the live feed: GET /api/v1/watch/{code}, server-sent events.
func (h *Hub) RegisterRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/v1/watch/{code}", h.serve)
}

func (h *Hub) serve(w http.ResponseWriter, req *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	code := Code(req.PathValue("code"))
	if code == "" {
		http.Error(w, "A lobby's code is 8 letters and digits.", http.StatusNotFound)
		return
	}
	address := h.clientIP(req)
	if !h.enter(address) {
		http.Error(w, "Too many people are watching.", http.StatusServiceUnavailable)
		return
	}
	defer h.exit(address)
	r, b := h.watch(code)
	if r == nil {
		http.Error(w, "Too many races are being watched.", http.StatusServiceUnavailable)
		return
	}
	defer r.leave(b)

	out := http.NewResponseController(w)
	out.SetReadDeadline(time.Time{}) // (the server's own, meant for uploads, would end the stream)
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("X-Accel-Buffering", "no")
	write := func(format string, args ...any) bool {
		out.SetWriteDeadline(time.Now().Add(writeWithin))
		_, err := fmt.Fprintf(w, format, args...)
		return err == nil && out.Flush() == nil
	}
	if !write("retry: 3000\n\n") {
		return
	}
	tick := time.NewTicker(keepAlive)
	defer tick.Stop()
	for {
		select {
		case <-req.Context().Done():
			return
		case <-tick.C:
			if !write(": still here\n\n") {
				return
			}
		case e, ok := <-b.events:
			if !ok || !write("event: %s\ndata: %s\n\n", e.name, e.data) || e.last {
				return
			}
		}
	}
}
