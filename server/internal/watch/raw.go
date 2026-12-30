package watch

import (
	"context"
	"encoding/binary"
	"log"
	"math/bits"
	"net"
	"net/http"
	"sync"
	"time"

	"github.com/coder/websocket"
)

// The game in a browser (GT4 R-Spec's docs/WEB.md) watches a race as the game does anywhere, but a web page has no UDP. Its
// datagrams come here over a WebSocket, a binary message each, and it gets the relay's as they are. The page's bytes never go on
// to the relay: of a request only the game's version and the parts of the card it lacks are read, and the bridge asks for itself,
// once for a race however many pages watch it. What the relay said last is kept, so a page that comes later costs it nothing.

const (
	rawRequestLimit = 512
	rawBuffer       = 512 // messages to a page that is loading (a feed is ten a second)
	infoEvery       = time.Second
)

type rawKey struct {
	code    string
	version gameVersion // (the relay answers each version for itself)
}

type rawPage struct {
	out chan []byte
}

func (p *rawPage) send(b []byte) bool {
	select {
	case p.out <- b:
		return true
	default:
		return false
	}
}

type rawRace struct {
	hub *Hub
	key rawKey

	mu      sync.Mutex
	pages   map[*rawPage]bool
	empty   time.Time
	ended   bool
	info    []byte // the newest WatchInfo, as it came
	note    []byte
	cardID  uint32
	parts   [][]byte // CardPart datagrams
	missing uint64   // parts a page asked for that are not here
}

// rawRequest reads a page's datagram: Watch, CardGet or Unwatch for the race of `code`.
func rawRequest(b []byte, code string) (kind uint8, version gameVersion, card uint32, missing uint64, ok bool) {
	kind, r, ok := parseDatagram(b)
	if !ok || (kind != msgWatch && kind != msgCardGet && kind != msgUnwatch) {
		return 0, version, 0, 0, false
	}
	r.u64() // the cookie: the bridge has its own
	for i := range version {
		version[i] = r.u16()
	}
	if Code(r.str()) != code {
		return 0, version, 0, 0, false
	}
	if kind == msgCardGet {
		card, missing = r.u32(), r.u64()
	}
	return kind, version, card, missing, !r.bad
}

func (h *Hub) removeRaw(r *rawRace) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.raw[r.key] == r {
		delete(h.raw, r.key)
	}
}

func (h *Hub) watchRaw(key rawKey) (*rawRace, *rawPage) {
	h.mu.Lock()
	defer h.mu.Unlock()
	p := &rawPage{out: make(chan []byte, rawBuffer)}
	if r := h.raw[key]; r != nil {
		r.mu.Lock()
		defer r.mu.Unlock()
		if !r.ended {
			r.pages[p] = true
			return r, p
		}
	} else if len(h.races)+len(h.raw) >= maxRaces {
		return nil, nil
	}
	r := &rawRace{hub: h, key: key, pages: map[*rawPage]bool{p: true}}
	h.raw[key] = r
	go r.run()
	return r, p
}

func (r *rawRace) leave(p *rawPage) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.dropLocked(p)
}

func (r *rawRace) dropLocked(p *rawPage) {
	if r.pages[p] {
		delete(r.pages, p)
		close(p.out)
		if len(r.pages) == 0 {
			r.empty = time.Now()
		}
	}
}

// ask answers a page's request from what is here, and notes what must be asked of the relay.
func (r *rawRace) ask(p *rawPage, kind uint8, card uint32, missing uint64) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if !r.pages[p] {
		return
	}
	switch kind {
	case msgWatch:
		if r.info != nil {
			p.send(r.info)
		}
		if r.note != nil {
			p.send(r.note)
		}
	case msgCardGet:
		if card != r.cardID || card == 0 {
			return
		}
		for i, part := range r.parts {
			if missing>>i&1 == 0 {
				continue
			}
			if part != nil {
				p.send(part)
			} else {
				r.missing |= 1 << i
			}
		}
	}
}

func (r *rawRace) toAll(b []byte) {
	for p := range r.pages {
		if !p.send(b) { // (too slow: its page connects anew)
			r.dropLocked(p)
		}
	}
}

// take keeps and passes on a datagram of the relay's. False: nothing more will come.
func (r *rawRace) take(kind uint8, body *reader, whole []byte) bool {
	b := append([]byte{}, whole...)
	r.mu.Lock()
	defer r.mu.Unlock()
	switch kind {
	case msgWatchInfo:
		state := body.u8()
		body.u16()
		body.u16()
		id, count := body.u32(), int(body.u8())
		if body.bad || count > maxCardParts {
			return true
		}
		if state != watchRacing || id != r.cardID {
			r.note, r.missing, r.cardID, r.parts = nil, 0, 0, nil
			if state == watchRacing && id != 0 && count > 0 {
				r.cardID, r.parts = id, make([][]byte, count)
			}
		}
		r.info = b
	case msgCardPart:
		id, part, count := body.u32(), int(body.u8()), int(body.u8())
		if body.bad || id != r.cardID || count != len(r.parts) || part >= count {
			return true
		}
		r.parts[part] = b
		r.missing &^= 1 << part
	case msgNote:
		r.note = b
	case msgFeed:
	case msgError:
		code := body.u8()
		if code == 4 && r.info != nil { // (busy: asked again in its time)
			return true
		}
		r.toAll(b)
		return false
	default:
		return true
	}
	r.toAll(b)
	return true
}

func (r *rawRace) run() {
	defer func() {
		r.hub.removeRaw(r)
		r.mu.Lock()
		defer r.mu.Unlock()
		r.ended = true
		for p := range r.pages {
			r.dropLocked(p)
		}
	}()
	conn, err := net.Dial("udp", r.hub.relay)
	if err != nil {
		log.Printf("Watch: the relay server: %v", err)
		return
	}
	defer conn.Close()
	var (
		opened, heard  = time.Now(), time.Now()
		asked, cardAsk time.Time
		cookie         uint64
		answered       bool
		buffer         [2048]byte
	)
	defer func() { conn.Write(request(msgUnwatch, cookie, r.key.version, r.key.code, nil)) }()
	for {
		now := time.Now()
		r.mu.Lock()
		leave := len(r.pages) == 0 && now.Sub(r.empty) > lingerFor
		card, missing := r.cardID, r.missing
		r.mu.Unlock()
		if leave || !answered && now.Sub(opened) > silentFor || now.Sub(heard) > lostFor {
			return // (the pages' own clocks tell their players why)
		}
		every := askFirst
		if answered {
			every = infoEvery
		}
		if now.Sub(asked) >= every {
			asked = now
			conn.Write(request(msgWatch, cookie, r.key.version, r.key.code, nil))
		}
		if card != 0 && bits.OnesCount64(missing) > 0 && now.Sub(cardAsk) >= cardEvery {
			cardAsk = now
			conn.Write(request(msgCardGet, cookie, r.key.version, r.key.code,
				binary.LittleEndian.AppendUint64(binary.LittleEndian.AppendUint32(nil, card), missing)))
		}
		conn.SetReadDeadline(now.Add(50 * time.Millisecond))
		n, err := conn.Read(buffer[:])
		if err != nil {
			if timeout, ok := err.(net.Error); !ok || !timeout.Timeout() {
				time.Sleep(100 * time.Millisecond)
			}
			continue
		}
		kind, body, ok := parseDatagram(buffer[:n])
		if !ok {
			continue
		}
		heard = time.Now()
		if kind == msgChallenge {
			body.u8()
			if c := body.u64(); !body.bad && c != cookie {
				cookie, asked, cardAsk = c, time.Time{}, time.Time{}
			}
			continue
		}
		answered = answered || kind == msgWatchInfo
		if !r.take(kind, body, buffer[:n]) {
			return
		}
	}
}

// RegisterRawRoutes adds the game's own feed: GET /api/v1/watch/raw/{code}, a WebSocket. origins: other sites whose pages may
// open it (the site's own always may).
func (h *Hub) RegisterRawRoutes(mux *http.ServeMux, origins ...string) {
	mux.HandleFunc("GET /api/v1/watch/raw/{code}", func(w http.ResponseWriter, req *http.Request) { h.serveRaw(w, req, origins) })
}

func (h *Hub) serveRaw(w http.ResponseWriter, req *http.Request, origins []string) {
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
	http.NewResponseController(w).SetReadDeadline(time.Time{}) // (the server's own, meant for uploads, would end it)
	ws, err := websocket.Accept(w, req, &websocket.AcceptOptions{OriginPatterns: origins})
	if err != nil {
		return
	}
	defer ws.CloseNow()
	ws.SetReadLimit(rawRequestLimit)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	// The first request says which version's race it is.
	first, stop := context.WithTimeout(ctx, writeWithin)
	_, data, err := ws.Read(first)
	stop()
	if err != nil {
		return
	}
	kind, version, card, missing, ok := rawRequest(data, code)
	if !ok || kind == msgUnwatch {
		return
	}
	r, p := h.watchRaw(rawKey{code, version})
	if r == nil {
		ws.Close(websocket.StatusTryAgainLater, "too many races are being watched")
		return
	}
	defer r.leave(p)
	r.ask(p, kind, card, missing)

	go func() { // the page's requests: a game asks at most a few times a second
		defer cancel()
		tokens, at := 20.0, time.Now()
		for {
			quiet, stop := context.WithTimeout(ctx, lingerFor+20*time.Second)
			_, data, err := ws.Read(quiet)
			stop()
			if err != nil {
				return
			}
			now := time.Now()
			tokens, at = min(20, tokens+10*now.Sub(at).Seconds()), now
			if tokens < 1 {
				continue
			}
			tokens--
			kind, asked, card, missing, ok := rawRequest(data, code)
			if !ok || asked != version || kind == msgUnwatch {
				return
			}
			r.ask(p, kind, card, missing)
		}
	}()
	for {
		select {
		case <-ctx.Done():
			return
		case b, ok := <-p.out:
			if !ok {
				ws.Close(websocket.StatusNormalClosure, "")
				return
			}
			out, stop := context.WithTimeout(ctx, writeWithin)
			err := ws.Write(out, websocket.MessageBinary, b)
			stop()
			if err != nil {
				return
			}
		}
	}
}
