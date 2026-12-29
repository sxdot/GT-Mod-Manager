package watch

import (
	"bufio"
	"encoding/binary"
	"encoding/json"
	"math"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func le16(b []byte, v int) []byte { return binary.LittleEndian.AppendUint16(b, uint16(v)) }
func le32(b []byte, v int) []byte { return binary.LittleEndian.AppendUint32(b, uint32(v)) }

func testCard() []byte {
	b := appendStr(appendStr(appendStr([]byte{1}, "gt4-specii"), "oval"), "Friday\nraces")
	b = append(le16(b, 3), 5, 0, 0, 0, 0, 0, 3)
	car := func(id byte, name string, choice []byte) {
		b = append(appendStr(append(b, id), name), le16(nil, len(choice))...)
		b = append(b, choice...)
	}
	stock := append(appendStr(nil, "rx7"), 0, 0, 1, 0)
	stock = append(stock, make([]byte, 8)...)
	garage := append(appendStr(nil, "nsx"), 0, 0, 17, 0)
	garage = append(garage, make([]byte, 8+garageBytes)...)
	mod := append(append([]byte{}, stock...), 'P')
	mod = appendStr(le32(appendStr(mod, strings.Repeat("a", 64)), 99), "gt90")
	car(0, "Ann", stock)
	car(2, "Bo", garage)
	car(0x81, "Cy", mod)
	return b
}

func TestDecodeCard(t *testing.T) {
	c, err := decodeCard(testCard())
	if err != nil {
		t.Fatal(err)
	}
	if c.course != "oval" || c.lobby != "Fridayraces" || c.laps != 5 || len(c.cars) != 3 {
		t.Fatalf("card %+v", c)
	}
	if c.cars[1].player != "Bo" || c.cars[1].label != "nsx" || c.cars[2].donor != "gt90" || !cpuID(c.cars[2].id) {
		t.Fatalf("cars %+v", c.cars)
	}
	whole := testCard()
	for n := range whole { // (whatever is cut off, no panic)
		if _, err := decodeCard(whole[:n]); err == nil {
			t.Fatalf("a card of %d of %d bytes was taken", n, len(whole))
		}
	}
	if _, err := decodeCard([]byte(strings.Replace(string(whole), "oval", "../x", 1))); err == nil {
		t.Fatal("a course's name with a path was taken")
	}
}

func TestDecodeNote(t *testing.T) {
	b := append(le16([]byte{1}, 3), 2)
	b = le32(le32(le32(append(b, 0, 0, 2, 1), 61000), 60001), 59001)
	b = le32(le32(le32(le32(append(b, 2, 1, 3, 3), 0), 0), 0), 540001)
	round, cars, err := decodeNote(b)
	if err != nil || round != 3 || len(cars) != 2 {
		t.Fatal(round, cars, err)
	}
	if cars[0] != (carLaps{ID: 0, Counter: 2, Laps: 1, Base: 61000, Last: 60000, Best: 59000, Finish: -1}) {
		t.Fatalf("%+v", cars[0])
	}
	if !cars[1].Finished || cars[1].Finish != 180000 || cars[1].Best != -1 {
		t.Fatalf("%+v", cars[1])
	}
}

func stateBytes(id byte, clockMS, laps int, x, y float64) []byte {
	b := le32(le32([]byte{id}, clockMS), clockMS*3)
	b = append(b, 0, byte(laps), 0, 0)
	for _, v := range []float64{x, y, 1, 30, 40, 0, 0} {
		b = binary.LittleEndian.AppendUint32(b, math.Float32bits(float32(v)))
	}
	return append(b, make([]byte, 70)...)
}

func feedBytes(states ...[]byte) []byte {
	b := []byte{byte(len(states))}
	for _, s := range states {
		b = append(append(b, byte(len(s))), s...)
	}
	return b
}

func TestDecodeFeed(t *testing.T) {
	bad := stateBytes(2, 1000, 0, math.NaN(), 0)
	got := decodeFeed(&reader{b: feedBytes(stateBytes(0, 2000, 1, 10, -20), bad, stateBytes(99, 1, 0, 0, 0))})
	if len(got) != 1 {
		t.Fatalf("%+v", got)
	}
	s := got[0]
	if s.clock != 2000 || s.laps != 1 || s.x != 10 || s.y != -20 || math.Abs(s.kmh-180) > 0.01 || math.Abs(s.heading-math.Pi/2) > 1e-6 {
		t.Fatalf("%+v", s)
	}
	if got := decodeFeed(&reader{b: []byte{5, 200, 1}}); len(got) != 0 {
		t.Fatal("a cut feed was taken")
	}
}

// drive sends a car round a circle of 1000 m, `laps` times at `speed` m/s.
func drive(m *mapper, id uint8, radius float64, laps int, speed float64) (changed int) {
	length := 2 * math.Pi * radius
	for i := 0; ; i++ {
		d := float64(i) * speed / 10
		if d > length*float64(laps)+speed {
			return
		}
		a := d / radius
		if _, c := m.add(carState{id: id, clock: int64(i) * 100, laps: int(d / length), x: radius * math.Cos(a), y: radius * math.Sin(a)}); c {
			changed++
		}
	}
}

func TestMapper(t *testing.T) {
	file := filepath.Join(t.TempDir(), "lines", "oval.json")
	radius := 1000 / (2 * math.Pi)
	m := newMapper(file, 1000)
	if drive(m, 0, radius, 1, 40); m.line != nil {
		t.Fatal("a lap not seen from the start line was taken")
	}
	if len(m.places) < 100 {
		t.Fatalf("only %d places seen", len(m.places))
	}
	if n := drive(m, 1, radius, 3, 40); n != 1 || m.line == nil {
		t.Fatalf("%d lines from two whole laps", n)
	}
	if n := pathLength(m.line.Points); math.Abs(n-1000) > 20 {
		t.Fatalf("the line is %.0f m long", n)
	}
	again := newMapper(file, 1000)
	if again.line == nil || !again.stored {
		t.Fatal("the line was not kept")
	}
	if drive(again, 0, radius, 2, 50); again.line.LapMS > 21000 {
		t.Fatal("a cleaner lap did not replace the line")
	}
	if wrong := newMapper(file, 3000); wrong.line != nil {
		t.Fatal("a line of another length was taken for the track's")
	}
	short := newMapper("", 3000)
	if drive(short, 0, radius, 3, 40); short.line != nil {
		t.Fatal("a lap of another length was taken for the track's")
	}
}

// fakeRelay speaks the relay's side of one race.
type fakeRelay struct {
	conn       net.PacketConn
	host       gameVersion // refuses other lines' spectators
	watches    atomic.Int32
	unwatches  atomic.Int32
	state      atomic.Int32
	challenged atomic.Bool
}

const fakeCookie = 0x1122334455667788

func startFakeRelay(t *testing.T) *fakeRelay {
	conn, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	f := &fakeRelay{conn: conn, host: gameVersion{1, 3, 0}}
	t.Cleanup(func() { conn.Close() })
	go f.run()
	return f
}

func (f *fakeRelay) run() {
	whole := testCard()
	split := len(whole) / 2
	parts := [][]byte{whole[:split], whole[split:]}
	var b [2048]byte
	for {
		n, from, err := f.conn.ReadFrom(b[:])
		if err != nil {
			return
		}
		kind, r, ok := parseDatagram(b[:n])
		if !ok || n < minRequest {
			continue
		}
		send := func(d []byte) { f.conn.WriteTo(d, from) }
		cookie, version := r.u64(), gameVersion{r.u16(), r.u16(), r.u16()}
		if cookie != fakeCookie {
			f.challenged.Store(true)
			send(binary.LittleEndian.AppendUint64(append(datagram(msgChallenge), kind), fakeCookie))
			continue
		}
		if r.str() != "ABCD2345" {
			send(append(datagram(msgWatchInfo), watchNoSession, 0, 0, 0, 0, 0, 0, 0, 0, 0))
			continue
		}
		switch kind {
		case msgWatch:
			if version[1] != f.host[1] {
				send(appendStr(append(datagram(msgError), 5), "the host has version 1.3.0 (you have 1.2.0): update to join"))
				continue
			}
			f.watches.Add(1)
			info := le16(le16(append(datagram(msgWatchInfo), byte(f.state.Load())), 1), 3)
			info = append(le32(info, int(cardID(whole))), byte(len(parts)))
			send(info)
		case msgCardGet:
			r.u32()
			missing := r.u64()
			for i, p := range parts {
				if missing>>i&1 != 0 {
					send(append(append(le32(datagram(msgCardPart), int(cardID(whole))), byte(i), byte(len(parts))), p...))
				}
			}
			note := le32(le32(le32(append(append(le16([]byte{1}, 3), 1), 0, 0, 1, 0), 0), 0), 0)
			time.AfterFunc(50*time.Millisecond, func() {
				send(append(datagram(msgNote), note...))
				send(append(datagram(msgFeed), feedBytes(stateBytes(0, 100, 0, 5, 6), stateBytes(2, 100, 0, 1, 2))...))
			})
		case msgUnwatch:
			f.unwatches.Add(1)
		}
	}
}

func testSite(t *testing.T, relay string) *httptest.Server {
	hub := NewHub(relay, t.TempDir(), func() string { return "1.2.0" }, func(r *http.Request) string { return "203.0.113.7" }, Names{
		Car: func(label string) string {
			return map[string]string{"rx7": "Mazda RX-7"}[label]
		},
		Course: func(string) (string, float64) { return "Test Oval", 0 },
	})
	mux := http.NewServeMux()
	hub.RegisterRoutes(mux)
	site := httptest.NewUnstartedServer(mux)
	site.Config.ReadTimeout = 300 * time.Millisecond // (the stream outlives it)
	site.Start()
	t.Cleanup(site.Close)
	return site
}

func watchRace(t *testing.T, site, code string, until func(name, data string) bool) {
	t.Helper()
	response, err := (&http.Client{Timeout: 15 * time.Second}).Get(site + "/api/v1/watch/" + code)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		t.Fatal(response.Status)
	}
	lines := bufio.NewScanner(response.Body)
	name := ""
	for lines.Scan() {
		if v, ok := strings.CutPrefix(lines.Text(), "event: "); ok {
			name = v
		} else if v, ok := strings.CutPrefix(lines.Text(), "data: "); ok && until(name, v) {
			return
		}
	}
	t.Fatalf("the stream ended early: %v", lines.Err())
}

func TestWatchARace(t *testing.T) {
	relay := startFakeRelay(t)
	site := testSite(t, relay.conn.LocalAddr().String())
	seen := map[string]string{}
	all := func(name, data string) bool {
		seen[name] = data
		return seen["card"] != "" && seen["laps"] != "" && seen["cars"] != "" && seen["places"] != ""
	}
	watchRace(t, site.URL, "abcd-2345", all)
	if !relay.challenged.Load() {
		t.Error("no cookie was asked for")
	}
	var c cardMessage
	if err := json.Unmarshal([]byte(seen["card"]), &c); err != nil {
		t.Fatal(err)
	}
	if c.Course != "Test Oval" || c.Laps != 5 || len(c.Cars) != 3 || c.Cars[0].Car != "Mazda RX-7" || c.Cars[1].Car != "nsx" || !c.Cars[2].CPU {
		t.Errorf("card %+v", c)
	}
	if seen["cars"] != "[[0,100,5,6,1.57,180],[2,100,1,2,1.57,180]]" {
		t.Error(seen["cars"])
	}

	// One who comes later gets the race so far, by the same one spectator at the relay.
	seen = map[string]string{}
	started := time.Now()
	watchRace(t, site.URL, "ABCD2345", func(name, data string) bool {
		seen[name] = data
		return seen["card"] != "" && seen["laps"] != "" && seen["places"] != ""
	})
	if time.Since(started) > time.Second {
		t.Error("the second browser waited for the race")
	}

	// The race ends, the stream goes on past the server's ReadTimeout; the lobby closes, the stream ends.
	relay.state.Store(watchWaiting)
	watchRace(t, site.URL, "ABCD2345", func(name, data string) bool {
		if name == "state" && strings.Contains(data, `"waiting"`) {
			relay.state.Store(watchNoSession)
		}
		return name == "state" && strings.Contains(data, "The lobby is closed.")
	})
}

func TestNoSuchLobby(t *testing.T) {
	relay := startFakeRelay(t)
	site := testSite(t, relay.conn.LocalAddr().String())
	watchRace(t, site.URL, "ZZZZ9999", func(name, data string) bool {
		return name == "state" && strings.Contains(data, "The lobby is closed.")
	})
	for _, code := range []string{"nope", "ABCD0000", "ABCD-23456"} {
		response, err := http.Get(site.URL + "/api/v1/watch/" + code)
		if err != nil {
			t.Fatal(err)
		}
		response.Body.Close()
		if response.StatusCode != http.StatusNotFound {
			t.Errorf("%s: %s", code, response.Status)
		}
	}
}

func TestLimits(t *testing.T) {
	h := NewHub("127.0.0.1:9", "", func() string { return "" }, nil, Names{})
	for i := range maxPerAddress {
		if !h.enter("a") {
			t.Fatal("refused at", i)
		}
	}
	if h.enter("a") || !h.enter("b") {
		t.Fatal("the limit for one address does not hold")
	}
	h.exit("a")
	if !h.enter("a") {
		t.Fatal("a place was not given back")
	}
	for i := range maxRaces {
		if r, _ := h.watch("RACE222" + string(codeAlphabet[i])); r == nil {
			t.Fatal("refused race", i)
		}
	}
	if r, _ := h.watch("RACE333A"); r != nil {
		t.Fatal("more races than the relay allows")
	}
}

func TestMapperKeepsNothingBroken(t *testing.T) {
	file := filepath.Join(t.TempDir(), "x.json")
	os.WriteFile(file, []byte(`{"points":[[1,2]]}`), 0o600)
	if newMapper(file, 0).line != nil {
		t.Fatal("a broken line was taken")
	}
}
