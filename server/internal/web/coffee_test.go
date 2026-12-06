package web

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestCoffeeBadgeCount(t *testing.T) {
	calls := 0
	page := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		w.Write([]byte(`<script>{"public_supporter_count":7}</script>`))
	}))
	defer page.Close()
	b := &coffeeBadge{svg: []byte(`<svg><text>0</text></svg>`), page: page.URL, client: page.Client()}
	for i := 0; i < 2; i++ {
		rr := httptest.NewRecorder()
		b.ServeHTTP(rr, httptest.NewRequest("GET", "/coffee.svg", nil))
		if !strings.Contains(rr.Body.String(), ">7</text>") {
			t.Fatal(rr.Body.String())
		}
	}
	if calls != 1 {
		t.Fatal("count not cached", calls)
	}
}
