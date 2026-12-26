package web

import (
	"html/template"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestJoinTarget(t *testing.T) {
	for _, c := range []struct{ game, code, server, link string }{
		{"gt4r", "ABCD-2345", "", "gt4r://join/ABCD-2345"},
		{"GT3R", "abcd2345", "", "gt3r://join/ABCD-2345"},
		{"gt3r", "ABCD2345", "relay.example.org:7650", "gt3r://join/ABCD-2345?server=relay.example.org%3A7650"},
		{"gt3r", "ABCD2345", "[::1]:7650", "gt3r://join/ABCD-2345?server=%5B%3A%3A1%5D%3A7650"},
	} {
		link, _, _, ok := joinTarget(c.game, c.code, c.server)
		if !ok || link != c.link {
			t.Errorf("%v: %q %v", c, link, ok)
		}
	}
	for _, c := range [][3]string{
		{"gt5", "ABCD2345", ""}, {"gt4r", "ABCD0000", ""}, {"gt4r", "ABC", ""}, {"gt4r", "ABCD2345", "a b"},
		{"gt4r", "ABCD2345", "x\"><script>"}, {"gt4r", "ABCDI2345", ""},
	} {
		if _, _, _, ok := joinTarget(c[0], c[1], c[2]); ok {
			t.Errorf("accepted %v", c)
		}
	}
}

func TestJoinPage(t *testing.T) {
	templates := template.Must(template.New("").Funcs(template.FuncMap{"asset": func(path string) string { return path }}).
		ParseFS(assets, "templates/join.html"))
	mux := http.NewServeMux()
	registerJoinRoutes(mux, templates)
	rr := httptest.NewRecorder()
	mux.ServeHTTP(rr, httptest.NewRequest("GET", "/join/gt4r/abcd-2345", nil))
	if rr.Code != 200 || !strings.Contains(rr.Body.String(), `href="gt4r://join/ABCD-2345"`) {
		t.Fatal(rr.Code, rr.Body.String())
	}
	rr = httptest.NewRecorder()
	mux.ServeHTTP(rr, httptest.NewRequest("GET", "/join/gt4r/nope", nil))
	if rr.Code != 404 {
		t.Fatal(rr.Code)
	}
}

func TestAndroidJoinLink(t *testing.T) {
	for in, want := range map[string]string{
		"gt4r://join/ABCD-2345":                   "intent://join/ABCD-2345#Intent;scheme=gt4r;end",
		"gt3r://join/ABCD-2345?server=a.b%3A9000": "intent://join/ABCD-2345?server=a.b%3A9000#Intent;scheme=gt3r;end",
	} {
		if got := androidJoinLink(in); got != want {
			t.Errorf("androidJoinLink(%q) = %q, want %q", in, got, want)
		}
	}
}
