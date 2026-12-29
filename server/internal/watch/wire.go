// Package watch shows GT4 R-Spec's online races on the website. It asks the relay server for a race as a spectating game does
// (the game's docs/specs/spectate.md), once however many people look, and passes it to browsers as server-sent events.
package watch

import (
	"encoding/binary"
	"errors"
	"hash/fnv"
	"math"
	"strings"
)

// The relay's control datagrams ("GT3S", u16 version, u8 type, body; little endian): the engine's net/rendezvous.h and, for
// spectating, net/spectate.h.
const (
	rvVersion  = 3
	rvHeader   = 7
	minRequest = 64

	msgError     = 10
	msgChallenge = 11
	msgWatch     = 32
	msgWatchInfo = 33
	msgCardGet   = 34
	msgCardPart  = 35
	msgFeed      = 36
	msgNote      = 37
	msgUnwatch   = 38

	watchRacing     = 0
	watchWaiting    = 1
	watchNotAllowed = 2
	watchNoSession  = 3
	watchFull       = 4

	maxCars      = 32
	maxCardParts = 48
	// A garage car's parts, settings and condition in a card (sim::Equipment::kSize and the condition's 0x20).
	garageBytes = 0x178 + 0x20
	gameID      = "gt4r-specii"
)

var errMalformed = errors.New("malformed relay data")

type reader struct {
	b   []byte
	bad bool
}

func (r *reader) take(n int) []byte {
	if r.bad || n > len(r.b) {
		r.bad = true
		return nil
	}
	out := r.b[:n]
	r.b = r.b[n:]
	return out
}

func (r *reader) u8() uint8 {
	if b := r.take(1); b != nil {
		return b[0]
	}
	return 0
}

func (r *reader) u16() uint16 {
	if b := r.take(2); b != nil {
		return binary.LittleEndian.Uint16(b)
	}
	return 0
}

func (r *reader) u32() uint32 {
	if b := r.take(4); b != nil {
		return binary.LittleEndian.Uint32(b)
	}
	return 0
}

func (r *reader) u64() uint64 {
	if b := r.take(8); b != nil {
		return binary.LittleEndian.Uint64(b)
	}
	return 0
}

func (r *reader) f32() float64 { return float64(math.Float32frombits(r.u32())) }

// str reads a name another player's game sent: anything but text is taken out.
func (r *reader) str() string {
	s := strings.ToValidUTF8(string(r.take(int(r.u8()))), "")
	return strings.Map(func(c rune) rune {
		if c < 0x20 || c == 0x7F {
			return -1
		}
		return c
	}, s)
}

func appendStr(b []byte, s string) []byte { return append(append(b, byte(len(s))), s...) }

type gameVersion [3]uint16

func appendVersion(b []byte, v gameVersion) []byte {
	for _, n := range v {
		b = binary.LittleEndian.AppendUint16(b, n)
	}
	return b
}

func datagram(kind uint8) []byte {
	return append(binary.LittleEndian.AppendUint16([]byte("GT3S"), rvVersion), kind)
}

// request makes a spectator's request about a lobby; extra are the fields after its code.
func request(kind uint8, cookie uint64, version gameVersion, code string, extra []byte) []byte {
	b := binary.LittleEndian.AppendUint64(datagram(kind), cookie)
	b = appendStr(appendVersion(b, version), code)
	b = append(b, extra...)
	b = appendVersion(appendStr(b, gameID), version)
	for len(b) < minRequest {
		b = append(b, 0)
	}
	return b
}

func parseDatagram(b []byte) (kind uint8, body *reader, ok bool) {
	if len(b) < rvHeader || string(b[:4]) != "GT3S" || binary.LittleEndian.Uint16(b[4:]) != rvVersion {
		return 0, nil, false
	}
	return b[6], &reader{b: b[rvHeader:]}, true
}

type cardCar struct {
	id     uint8
	player string
	label  string
	donor  string // a mod car's; "" for a disc car
}

// card is the race as its host's lobby loaded it.
type card struct {
	course, lobby, digest string
	laps                  int
	cars                  []cardCar // in grid order
}

func cardID(b []byte) uint32 {
	h := fnv.New32a()
	h.Write(b)
	if s := h.Sum32(); s != 0 {
		return s
	}
	return 1
}

func carID(id uint8) bool { return id < 16 || (id >= 0x80 && id < 0x80+maxCars-1) }
func cpuID(id uint8) bool { return id >= 0x80 }

func decodeCard(b []byte) (*card, error) {
	r := &reader{b: b}
	if r.u8() != 1 {
		return nil, errMalformed
	}
	r.str() // the disc
	c := &card{course: r.str(), lobby: r.str()}
	r.u16() // the round
	c.laps = min(max(int(r.u8()), 1), 99)
	r.take(5) // flags, handicap, boost, penalty, heavy
	n := int(r.u8())
	if r.bad || n < 1 || n > maxCars || !fileName(c.course) {
		return nil, errMalformed
	}
	seen := map[uint8]bool{}
	for range n {
		car := cardCar{id: r.u8(), player: r.str()}
		choice := &reader{b: r.take(int(r.u16()))}
		car.label = choice.str()
		choice.take(2) // paint, tires
		flags := choice.u8()
		choice.take(1 + 8) // driver, digest
		if flags&16 != 0 {
			choice.take(garageBytes)
		}
		if !choice.bad && len(choice.b) > 0 && choice.u8() == 'P' {
			choice.str() // the package's hash
			choice.u32() // and size
			car.donor = choice.str()
		}
		if r.bad || choice.bad || !carID(car.id) || seen[car.id] {
			return nil, errMalformed
		}
		seen[car.id] = true
		c.cars = append(c.cars, car)
	}
	if len(r.b) > 0 { // a mod course's
		c.digest = r.str()
	}
	if r.bad || (c.digest != "" && !fileName(c.digest)) {
		return nil, errMalformed
	}
	return c, nil
}

// fileName: the course's label becomes a file's name.
func fileName(s string) bool {
	if s == "" || len(s) > 64 {
		return false
	}
	for _, c := range s {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '_' || c == '-') {
			return false
		}
	}
	return true
}

// carLaps is where a car is in its race by the host's word. Times in milliseconds of the race's clock; -1: none.
type carLaps struct {
	ID       uint8 `json:"id"`
	Finished bool  `json:"finished,omitempty"`
	Retired  bool  `json:"retired,omitempty"`
	Counter  int   `json:"counter"` // line crossings: 0 behind the line on the grid
	Laps     int   `json:"laps"`    // completed
	Base     int64 `json:"base"`    // when its current lap began
	Last     int64 `json:"last"`
	Best     int64 `json:"best"`
	Finish   int64 `json:"finish"`
}

func decodeNote(b []byte) (round uint16, cars []carLaps, err error) {
	r := &reader{b: b}
	if r.u8() != 1 {
		return 0, nil, errMalformed
	}
	round = r.u16()
	n := int(r.u8())
	for range n {
		c := carLaps{ID: r.u8(), Finish: -1}
		flags := r.u8()
		c.Finished, c.Retired = flags&1 != 0, flags&2 != 0
		c.Counter, c.Laps = int(r.u8()), int(r.u8())
		c.Base, c.Last, c.Best = int64(r.u32()), int64(r.u32())-1, int64(r.u32())-1
		if c.Finished {
			if units := int64(r.u32()) - 1; units >= 0 {
				c.Finish = units / 3 // (1/3000 s)
			}
		}
		cars = append(cars, c)
	}
	if r.bad {
		return 0, nil, errMalformed
	}
	return round, cars, nil
}

// carState is a car at a moment of the race: x and y on the ground (meters), z up.
type carState struct {
	id        uint8
	clock     int64 // ms
	laps      int
	respawned bool
	x, y, z   float64
	heading   float64 // the way it points, from +x to +y
	kmh       float64
}

func decodeFeed(r *reader) []carState {
	var out []carState
	n := int(r.u8())
	for range n {
		s := &reader{b: r.take(int(r.u8()))}
		if r.bad {
			break
		}
		c := carState{id: s.u8()}
		s.u32() // the step
		c.clock = int64(int32(s.u32())) / 3
		c.respawned = s.u8()&2 != 0
		c.laps = int(s.u8())
		s.take(2)
		c.x, c.y, c.z = s.f32(), s.f32(), s.f32()
		vx, vy := s.f32(), s.f32()
		s.f32()
		c.heading = math.Remainder(s.f32()+math.Pi/2, 2*math.Pi)
		c.kmh = math.Hypot(vx, vy) * 3.6
		if s.bad || !carID(c.id) || !within(1e5, c.x, c.y, c.z) || !within(2000, c.kmh) || !within(math.Pi+1, c.heading) {
			continue
		}
		out = append(out, c)
	}
	return out
}

func within(limit float64, values ...float64) bool {
	for _, v := range values {
		if !(math.Abs(v) <= limit) { // (NaN too)
			return false
		}
	}
	return true
}
