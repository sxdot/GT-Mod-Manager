package analytics

import (
	"net/http/httptest"
	"testing"
)

func TestParseUserAgent(t *testing.T) {
	cases := []struct {
		ua   string
		want Agent
	}{
		{"Mozilla/5.0 (X11; Linux x86_64; rv:133.0) Gecko/20100101 Firefox/133.0",
			Agent{"Firefox", "Linux", "Desktop", false}},
		{"Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36 Edg/131.0.0.0",
			Agent{"Edge", "Windows", "Desktop", false}},
		{"Mozilla/5.0 (Linux; Android 16; moto g 5G - 2025) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Mobile Safari/537.36",
			Agent{"Chrome", "Android", "Mobile", false}},
		{"Mozilla/5.0 (iPhone; CPU iPhone OS 18_1 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/18.1 Mobile/15E148 Safari/604.1",
			Agent{"Safari", "iOS", "Mobile", false}},
		{"Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/18.1 Safari/605.1.15",
			Agent{"Safari", "macOS", "Desktop", false}},
		{"Mozilla/5.0 (compatible; Googlebot/2.1; +http://www.google.com/bot.html)",
			Agent{"Bot / script", "Other", "Bot", true}},
		{"Mozilla/5.0 (compatible; Discordbot/2.0; +https://discordapp.com)",
			Agent{"Bot / script", "Other", "Bot", true}},
		{"curl/8.11.0", Agent{"Bot / script", "Other", "Bot", true}},
		{"", Agent{"Unknown", "Unknown", "Bot", true}},
	}
	for _, c := range cases {
		if got := ParseUserAgent(c.ua); got != c.want {
			t.Errorf("ParseUserAgent(%q) = %+v, want %+v", c.ua, got, c.want)
		}
	}
}

func TestClientIP(t *testing.T) {
	r := httptest.NewRequest("GET", "/", nil)
	r.RemoteAddr = "127.0.0.1:5555"
	r.Header.Set("X-Forwarded-For", "10.0.0.1, 203.0.113.7")
	if got := ClientIP(r); got != "203.0.113.7" {
		t.Fatalf("proxied IP = %q", got)
	}
	r.RemoteAddr = "198.51.100.2:5555"
	if got := ClientIP(r); got != "198.51.100.2" {
		t.Fatalf("direct IP = %q, forwarded header must be ignored", got)
	}
}

func TestTrackedPathAndReferrer(t *testing.T) {
	for path, want := range map[string]bool{"/": true, "/races": true, "/mods/gt4r/x": true,
		"/static/css/style.css": false, "/api/v1/health": false, "/admin/analytics": false} {
		if trackedPath(path) != want {
			t.Errorf("trackedPath(%q) != %v", path, want)
		}
	}
	if got := referrerHost("https://www.reddit.com/r/x", "gtmods.privatedns.org"); got != "reddit.com" {
		t.Errorf("referrer = %q", got)
	}
	if got := referrerHost("https://gtmods.privatedns.org/races", "gtmods.privatedns.org"); got != "" {
		t.Errorf("own referrer = %q", got)
	}
	if isPublic("100.101.1.2") || isPublic("192.168.1.1") || !isPublic("8.8.8.8") {
		t.Error("isPublic misclassified")
	}
}
