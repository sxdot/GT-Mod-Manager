package watch

import (
	"encoding/binary"
	"encoding/json"
	"math"
	"net"
	"path/filepath"
	"regexp"
	"strconv"
	"sync"
	"time"
)

const (
	askEvery      = 2 * time.Second // the relay forgets a spectator after 15 s
	askFirst      = 500 * time.Millisecond
	cardEvery     = 400 * time.Millisecond
	silentFor     = 6 * time.Second  // a relay that never answers
	lostFor       = 12 * time.Second // one that fell silent
	newLobbyFor   = 1500 * time.Millisecond
	lingerFor     = 10 * time.Second // a race nobody looks at is kept this long (a reload)
	browserBuffer = 256
)

type event struct {
	name string
	data []byte
	last bool // nothing comes after it
}

func makeEvent(name string, v any) event {
	data, err := json.Marshal(v)
	if err != nil { // (only numbers checked finite, and text)
		data = []byte("null")
	}
	return event{name: name, data: data}
}

type browser struct {
	events chan event
}

// race is one lobby watched, for all the browsers that look at it.
type race struct {
	hub  *Hub
	code string

	mu       sync.Mutex
	browsers map[*browser]bool
	empty    time.Time // since when nobody looks
	ended    bool
	// What a browser that comes later is told first.
	state, card, laps, line *event
	places                  []point
}

// join adds a browser and gives it the race so far. False: the race has just ended.
func (r *race) join() (*browser, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.ended {
		return nil, false
	}
	b := &browser{events: make(chan event, browserBuffer)}
	for _, e := range []*event{r.state, r.card, r.line} {
		if e != nil {
			b.events <- *e
		}
	}
	if r.line == nil && len(r.places) > 0 {
		b.events <- makeEvent("places", r.places)
	}
	if r.laps != nil {
		b.events <- *r.laps
	}
	r.browsers[b] = true
	return b, true
}

func (r *race) leave(b *browser) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.browsers[b] {
		delete(r.browsers, b)
		if len(r.browsers) == 0 {
			r.empty = time.Now()
		}
	}
}

// send passes an event to every browser. One too slow to take it is let go; its page connects anew.
func (r *race) send(e event) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.sendLocked(e)
}

func (r *race) sendLocked(e event) {
	for b := range r.browsers {
		select {
		case b.events <- e:
		default:
			delete(r.browsers, b)
			close(b.events)
			if len(r.browsers) == 0 {
				r.empty = time.Now()
			}
		}
	}
}

func (r *race) sendKept(slot **event, e event) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if *slot != nil && string((*slot).data) == string(e.data) {
		return
	}
	*slot = &e
	r.sendLocked(e)
}

type stateMessage struct {
	State      string `json:"state"` // connecting, waiting, loading, racing, failed
	Message    string `json:"message,omitempty"`
	Spectators int    `json:"spectators"`
}

func (r *race) tell(state, message string, spectators int) {
	r.sendKept(&r.state, makeEvent("state", stateMessage{state, message, spectators}))
}

// fail ends the race for everybody.
func (r *race) fail(message string) {
	e := makeEvent("state", stateMessage{State: "failed", Message: message})
	e.last = true
	r.mu.Lock()
	defer r.mu.Unlock()
	r.ended = true
	r.sendLocked(e)
}

func (r *race) clear() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.card, r.laps, r.line, r.places = nil, nil, nil, nil
}

type carMessage struct {
	ID   uint8  `json:"id"`
	Name string `json:"name"`
	Car  string `json:"car"`
	CPU  bool   `json:"cpu,omitempty"`
}

type cardMessage struct {
	Round  uint16       `json:"round"`
	Lobby  string       `json:"lobby"`
	Course string       `json:"course"`
	Laps   int          `json:"laps"`
	Cars   []carMessage `json:"cars"`
}

var hostVersion = regexp.MustCompile(`the host has version (\d+)\.(\d+)\.(\d+)`)

func parseVersion(s string) (gameVersion, bool) {
	var v gameVersion
	m := versionNumber.FindStringSubmatch(s)
	if m == nil {
		return v, false
	}
	for i := range v {
		n, err := strconv.ParseUint(m[i+1], 10, 16)
		if err != nil {
			return v, false
		}
		v[i] = uint16(n)
	}
	return v, true
}

var versionNumber = regexp.MustCompile(`^v?(\d+)\.(\d+)\.(\d+)`)

// run speaks to the relay until the lobby closes or nobody has looked for a while.
func (r *race) run() {
	defer r.hub.remove(r)
	conn, err := net.Dial("udp", r.hub.relay)
	if err != nil {
		r.fail("The relay server was not reached.")
		return
	}
	defer conn.Close()

	version, ok := parseVersion(r.hub.version())
	if !ok {
		version = gameVersion{1, 2, 0}
	}
	var (
		opened, heard   = time.Now(), time.Now()
		asked, cardAsk  time.Time
		cookie          uint64
		answered, tried bool
		round           uint16
		id              uint32
		parts           [][]byte
		have            bool // the card
		m               *mapper
		buffer          [2048]byte
	)
	reset := func() {
		id, parts, have, m = 0, nil, false, nil
		r.clear()
	}
	defer func() { conn.Write(request(msgUnwatch, cookie, version, r.code, nil)) }()

	for {
		now := time.Now()
		r.mu.Lock()
		if len(r.browsers) == 0 && now.Sub(r.empty) > lingerFor {
			r.ended = true
			r.mu.Unlock()
			return
		}
		r.mu.Unlock()
		if !answered && now.Sub(opened) > silentFor {
			r.fail("The relay server did not answer.")
			return
		}
		if answered && now.Sub(heard) > lostFor {
			r.fail("The connection to the relay server was lost.")
			return
		}
		every := askFirst
		if answered {
			every = askEvery
		}
		if now.Sub(asked) >= every {
			asked = now
			conn.Write(request(msgWatch, cookie, version, r.code, nil))
		}
		if id != 0 && !have && now.Sub(cardAsk) >= cardEvery {
			cardAsk = now
			missing := uint64(0)
			for i, p := range parts {
				if p == nil {
					missing |= 1 << i
				}
			}
			conn.Write(request(msgCardGet, cookie, version, r.code,
				binary.LittleEndian.AppendUint64(binary.LittleEndian.AppendUint32(nil, id), missing)))
		}

		conn.SetReadDeadline(now.Add(100 * time.Millisecond))
		n, err := conn.Read(buffer[:])
		if err != nil {
			if timeout, ok := err.(net.Error); !ok || !timeout.Timeout() {
				time.Sleep(100 * time.Millisecond) // (nobody listens there just now)
			}
			continue
		}
		kind, body, ok := parseDatagram(buffer[:n])
		if !ok {
			continue
		}
		heard = time.Now()
		switch kind {
		case msgChallenge:
			body.u8()
			if c := body.u64(); !body.bad && c != cookie {
				cookie, asked, cardAsk = c, time.Time{}, time.Time{}
			}
		case msgError:
			code, text := body.u8(), body.str()
			if body.bad || code == 4 && answered { // (busy: asked again in its time)
				continue
			}
			// A lobby of another version's players is watched as that version.
			if v := hostVersion.FindStringSubmatch(text); v != nil && !tried {
				if other, ok := parseVersion(v[1] + "." + v[2] + "." + v[3]); ok {
					version, tried, asked = other, true, time.Time{}
					continue
				}
			}
			if code == 6 {
				text = "This lobby cannot be watched from the website with its version of the game."
			} else if code == 5 || text == "" {
				text = "The relay server refused."
			}
			r.fail(text)
			return
		case msgWatchInfo:
			state, spectators, newRound := body.u8(), int(body.u16()), body.u16()
			newID, count := body.u32(), int(body.u8())
			if body.bad || state > watchFull {
				continue
			}
			// (a lobby just made: its host's first word of spectators may still be on its way)
			if !answered && state == watchNotAllowed && time.Since(opened) < newLobbyFor {
				continue
			}
			answered = true
			switch state {
			case watchNotAllowed:
				r.fail("The host does not allow spectators.")
				return
			case watchNoSession:
				r.fail("The lobby is closed.")
				return
			case watchFull:
				r.fail("Too many people are watching this race.")
				return
			}
			if newRound != round || state == watchWaiting && (id != 0 || have) {
				round = newRound
				reset()
			}
			if state == watchWaiting {
				r.tell("waiting", "", spectators)
				continue
			}
			if newID != 0 && newID != id && count > 0 && count <= maxCardParts {
				if have {
					reset()
				}
				id, parts, have, cardAsk = newID, make([][]byte, count), false, time.Time{}
			}
			if have {
				r.tell("racing", "", spectators)
			} else {
				r.tell("loading", "", spectators)
			}
		case msgCardPart:
			cid, part, count := body.u32(), int(body.u8()), int(body.u8())
			if body.bad || have || cid != id || count != len(parts) || part >= len(parts) || len(body.b) == 0 {
				continue
			}
			parts[part] = append([]byte{}, body.b...)
			var whole []byte
			missing := false
			for _, p := range parts {
				missing = missing || p == nil
				whole = append(whole, p...)
			}
			if missing {
				continue
			}
			if cardID(whole) != id { // (parts of two races: all again)
				parts = make([][]byte, len(parts))
				continue
			}
			c, err := decodeCard(whole)
			if err != nil {
				r.fail("This race cannot be shown on the website.")
				return
			}
			have = true
			m = r.start(c, round)
		case msgNote:
			noteRound, laps, err := decodeNote(body.b)
			if err == nil && noteRound == round && have {
				r.sendKept(&r.laps, makeEvent("laps", laps))
			}
		case msgFeed:
			if have {
				r.feed(m, decodeFeed(body))
			}
		}
	}
}

// start tells the browsers of a race that is on.
func (r *race) start(c *card, round uint16) *mapper {
	course, lengthM := r.hub.names.Course(c.course)
	if course == "" {
		course = c.course
	}
	msg := cardMessage{Round: round, Lobby: c.lobby, Course: course, Laps: c.laps}
	for _, car := range c.cars {
		name := r.hub.names.Car(car.label)
		if name == "" { // (a mod car)
			name = car.label
		}
		msg.Cars = append(msg.Cars, carMessage{car.id, car.player, name, cpuID(car.id)})
	}
	file := ""
	if r.hub.dir != "" {
		// (a mod course may have a disc course's label or another mod's)
		key := c.course
		if c.digest != "" {
			key, lengthM = key+"-"+c.digest, 0
		}
		file = filepath.Join(r.hub.dir, key+".json")
	}
	m := newMapper(file, lengthM)
	r.sendKept(&r.card, makeEvent("card", msg))
	if m.line != nil {
		r.sendKept(&r.line, makeEvent("line", m.line.Points))
	}
	r.mu.Lock()
	spectators := 0
	if r.state != nil {
		var s stateMessage
		json.Unmarshal(r.state.data, &s)
		spectators = s.Spectators
	}
	r.mu.Unlock()
	r.tell("racing", "", spectators)
	return m
}

func (r *race) feed(m *mapper, states []carState) {
	if len(states) == 0 {
		return
	}
	// [id, clock, x, y, heading, km/h]
	cars := make([][6]float64, 0, len(states))
	var fresh []point
	changed := false
	for _, s := range states {
		cars = append(cars, [6]float64{float64(s.id), float64(s.clock), math.Round(s.x*10) / 10, math.Round(s.y*10) / 10,
			math.Round(s.heading*100) / 100, math.Round(s.kmh)})
		f, c := m.add(s)
		fresh, changed = append(fresh, f...), changed || c
	}
	r.send(makeEvent("cars", cars))
	if len(fresh) > 0 {
		r.mu.Lock()
		r.places = append(r.places, fresh...)
		r.sendLocked(makeEvent("places", fresh))
		r.mu.Unlock()
	}
	if changed {
		r.sendKept(&r.line, makeEvent("line", m.line.Points))
	}
}
