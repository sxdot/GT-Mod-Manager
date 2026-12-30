package watch

import (
	"bytes"
	"context"
	"encoding/binary"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"
)

func TestRawRequest(t *testing.T) {
	v := gameVersion{1, 2, 0}
	extra := binary.LittleEndian.AppendUint64(binary.LittleEndian.AppendUint32(nil, 77), 5)
	kind, version, card, missing, ok := rawRequest(request(msgCardGet, 9, v, "ABCDEFGH", extra), "ABCDEFGH")
	if !ok || kind != msgCardGet || version != v || card != 77 || missing != 5 {
		t.Fatal(kind, version, card, missing, ok)
	}
	if _, _, _, _, ok := rawRequest(request(msgWatch, 0, v, "ABCDEFGJ", nil), "ABCDEFGH"); ok {
		t.Fatal("another lobby's request was taken")
	}
	if _, _, _, _, ok := rawRequest(datagram(msgFeed), "ABCDEFGH"); ok {
		t.Fatal("the relay's own message was taken from a page")
	}
	whole := request(msgCardGet, 9, v, "ABCDEFGH", extra)
	for n := range 34 {
		if _, _, _, _, ok := rawRequest(whole[:n], "ABCDEFGH"); ok {
			t.Fatalf("a request of %d bytes was taken", n)
		}
	}
}

// Two pages watch one race: the relay has one spectator, sees nothing of the pages' cookies, and gives each card part once.
func TestRawBridge(t *testing.T) {
	relay, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer relay.Close()
	const cookie = 0x1122334455667788
	card := bytes.Repeat([]byte{7}, 1500)
	id := cardID(card)
	var gets, badCookies atomic.Int32
	spectators := make(chan string, 1000)
	go func() {
		b := make([]byte, 2048)
		for {
			n, from, err := relay.ReadFrom(b)
			if err != nil {
				return
			}
			kind, r, ok := parseDatagram(b[:n])
			if !ok {
				continue
			}
			spectators <- from.String()
			if c := r.u64(); c == 0 {
				relay.WriteTo(binary.LittleEndian.AppendUint64(append(datagram(msgChallenge), kind), cookie), from)
				continue
			} else if c != cookie {
				badCookies.Add(1)
				continue
			}
			switch kind {
			case msgWatch:
				info := append(datagram(msgWatchInfo), watchRacing)
				info = append(le32(le16(le16(info, 1), 3), int(id)), 2)
				relay.WriteTo(info, from)
				relay.WriteTo(append(datagram(msgFeed), 0), from)
			case msgCardGet:
				gets.Add(1)
				for i, part := range [][]byte{card[:1024], card[1024:]} {
					relay.WriteTo(append(append(le32(datagram(msgCardPart), int(id)), byte(i), 2), part...), from)
				}
			}
		}
	}()

	mux := http.NewServeMux()
	NewHub(relay.LocalAddr().String(), "", func() string { return "" }, func(*http.Request) string { return "a" }, Names{}).RegisterRawRoutes(mux)
	site := httptest.NewServer(mux)
	defer site.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	v := gameVersion{1, 2, 0}
	page := func(own uint64) {
		ws, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(site.URL, "http")+"/api/v1/watch/raw/ABCD-EFGH", nil)
		if err != nil {
			t.Fatal(err)
		}
		defer ws.CloseNow()
		send := func(b []byte) {
			if err := ws.Write(ctx, websocket.MessageBinary, b); err != nil {
				t.Fatal(err)
			}
		}
		send(request(msgWatch, own, v, "ABCDEFGH", nil))
		parts := make([][]byte, 2)
		asked, fed := false, false
		for parts[0] == nil || parts[1] == nil || !fed {
			_, b, err := ws.Read(ctx)
			if err != nil {
				t.Fatal(err)
			}
			kind, r, ok := parseDatagram(b)
			if !ok {
				t.Fatalf("%x", b)
			}
			switch kind {
			case msgWatchInfo:
				if !asked {
					asked = true
					send(request(msgCardGet, own, v, "ABCDEFGH", binary.LittleEndian.AppendUint64(le32(nil, int(id)), 3)))
				}
			case msgCardPart:
				r.u32()
				i := r.u8()
				r.u8()
				parts[i] = r.b
			case msgFeed:
				fed = true
			case msgChallenge:
				t.Fatal("the relay's challenge reached a page")
			}
		}
		if !bytes.Equal(append(append([]byte{}, parts[0]...), parts[1]...), card) {
			t.Fatal("another card came")
		}
	}
	page(0)
	page(12345)
	if n := gets.Load(); n != 1 {
		t.Errorf("the relay was asked %d times for the card", n)
	}
	if badCookies.Load() != 0 {
		t.Error("a page's cookie reached the relay")
	}
	first := ""
	for range len(spectators) {
		s := <-spectators
		if first == "" {
			first = s
		}
		if s != first {
			t.Error("the relay had two spectators")
		}
	}
}

func TestRawForeignOrigin(t *testing.T) {
	mux := http.NewServeMux()
	NewHub("127.0.0.1:1", "", func() string { return "" }, func(*http.Request) string { return "a" }, Names{}).RegisterRawRoutes(mux)
	site := httptest.NewServer(mux)
	defer site.Close()
	_, res, err := websocket.Dial(context.Background(), "ws"+strings.TrimPrefix(site.URL, "http")+"/api/v1/watch/raw/ABCDEFGH",
		&websocket.DialOptions{HTTPHeader: http.Header{"Origin": {"https://elsewhere.example"}}})
	if err == nil || res == nil || res.StatusCode != http.StatusForbidden {
		t.Fatal("another site's page was let in", err)
	}
}
