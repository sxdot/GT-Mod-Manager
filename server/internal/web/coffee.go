package web

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"regexp"
	"strconv"
	"sync"
	"time"
)

// coffeeBadge serves the Buy Me a Coffee button with the live supporter count.
// The count is read from the public page and cached; if it cannot be read, the last
// known count is kept (0 before the first successful read).
type coffeeBadge struct {
	svg     []byte // template; the count goes where ">0</text>" is
	page    string
	client  *http.Client
	mu      sync.Mutex
	count   int
	checked time.Time
}

var supporterCount = regexp.MustCompile(`"public_supporter_count":(\d+)`)

const coffeeRefresh = 30 * time.Minute

func (c *coffeeBadge) current(ctx context.Context) int {
	c.mu.Lock()
	defer c.mu.Unlock()
	if time.Since(c.checked) < coffeeRefresh {
		return c.count
	}
	c.checked = time.Now()
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.page, nil)
	if err != nil {
		return c.count
	}
	resp, err := c.client.Do(req)
	if err != nil {
		return c.count
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if m := supporterCount.FindSubmatch(body); resp.StatusCode == http.StatusOK && m != nil {
		if n, err := strconv.Atoi(string(m[1])); err == nil {
			c.count = n
		}
	}
	return c.count
}

func (c *coffeeBadge) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	n := c.current(r.Context())
	w.Header().Set("Content-Type", "image/svg+xml")
	w.Header().Set("Cache-Control", "public, max-age=600")
	w.Write(bytes.Replace(c.svg, []byte(">0</text>"), []byte(">"+strconv.Itoa(n)+"</text>"), 1))
}
