package api

import (
	"net"
	"net/http"
	"sync"
	"time"
)

type rateEntry struct {
	count int
	reset time.Time
}

var rateLimiter = struct {
	sync.Mutex
	clients map[string]rateEntry
	global  rateEntry
	cleanup time.Time
}{
	clients: make(map[string]rateEntry),
}

func clientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)

	if err != nil {
		host = r.RemoteAddr
	}

	// Caddy is the only trusted local reverse proxy.
	ip := net.ParseIP(host)

	if ip != nil && ip.IsLoopback() {
		forwarded := r.Header.Get("X-Forwarded-For")

		if parsed := net.ParseIP(forwarded); parsed != nil {
			return parsed.String()
		}
	}

	return host
}

func allowAuthRequest(r *http.Request) bool {
	rateLimiter.Lock()
	defer rateLimiter.Unlock()

	now := time.Now()

	if now.Sub(rateLimiter.cleanup) >= time.Minute {
		for key, entry := range rateLimiter.clients {
			if !now.Before(entry.reset) {
				delete(rateLimiter.clients, key)
			}
		}
		rateLimiter.cleanup = now
	}

	if !now.Before(rateLimiter.global.reset) {
		rateLimiter.global = rateEntry{
			reset: now.Add(time.Minute),
		}
	}

	if rateLimiter.global.count >= 60 {
		return false
	}

	ip := clientIP(r)
	entry := rateLimiter.clients[ip]

	if !now.Before(entry.reset) {
		entry = rateEntry{
			reset: now.Add(time.Minute),
		}
	}

	if entry.count >= 5 {
		return false
	}

	entry.count++
	rateLimiter.clients[ip] = entry
	rateLimiter.global.count++

	return true
}
