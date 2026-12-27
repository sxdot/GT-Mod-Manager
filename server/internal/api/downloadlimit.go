package api

import (
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"gtmodmanager/server/internal/analytics"
)

const (
	// A new download waits this long for the address's last one to end: some phones cancel the browser's request
	// and ask again from their download manager.
	downloadGrace = 3 * time.Second
	// A download that has sent nothing for this long (a lost connection) no longer counts.
	downloadStalled = 2 * time.Minute
	// One write to a visitor may take this long.
	downloadWriteTimeout = 5 * time.Minute
)

const oneDownloadMessage = "You can download one mod at a time. Wait for your current download to finish, then try again."

var errDownloadReplaced = errors.New("a newer download took this one's place")

// transfer is a running download.
type transfer struct {
	moved    atomic.Int64 // when it last sent something, Unix nanoseconds
	replaced atomic.Bool
}

// downloadLimiter lets each address run one mod download at a time.
type downloadLimiter struct {
	mu      sync.Mutex
	active  map[string]*transfer
	refused map[string]time.Time // when an address's refusal was last logged
	grace   time.Duration        // 0: downloadGrace
}

// addressKey is what counts as one address. An IPv6 visitor has a whole /64 to pick from.
func addressKey(r *http.Request) string {
	host := analytics.ClientIP(r)
	if ip := net.ParseIP(host); ip != nil && ip.To4() == nil {
		return ip.Mask(net.CIDRMask(64, 128)).String()
	}
	return host
}

func (l *downloadLimiter) busy(key string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	t := l.active[key]
	return t != nil && time.Since(time.Unix(0, t.moved.Load())) < downloadStalled
}

func (l *downloadLimiter) tryStart(key string) *transfer {
	l.mu.Lock()
	defer l.mu.Unlock()
	if old := l.active[key]; old != nil {
		if time.Since(time.Unix(0, old.moved.Load())) < downloadStalled {
			return nil
		}
		old.replaced.Store(true)
	}
	t := &transfer{}
	t.moved.Store(time.Now().UnixNano())
	if l.active == nil {
		l.active = make(map[string]*transfer)
	}
	l.active[key] = t
	return t
}

// start returns the address's download, or nil when another one is still running.
func (l *downloadLimiter) start(r *http.Request, key string) *transfer {
	grace := l.grace
	if grace == 0 {
		grace = downloadGrace
	}
	deadline := time.Now().Add(grace)
	for {
		if t := l.tryStart(key); t != nil {
			return t
		}
		if time.Now().After(deadline) {
			return nil
		}
		select {
		case <-r.Context().Done():
			return nil
		case <-time.After(100 * time.Millisecond):
		}
	}
}

func (l *downloadLimiter) end(key string, t *transfer) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.active[key] == t {
		delete(l.active, key)
	}
}

// logRefusal says whether to log a refusal: one a minute for each address, so that hammering does not fill the log.
func (l *downloadLimiter) logRefusal(key string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := time.Now()
	if now.Sub(l.refused[key]) < time.Minute {
		return false
	}
	if l.refused == nil || len(l.refused) > 10000 {
		l.refused = make(map[string]time.Time)
	}
	l.refused[key] = now
	return true
}

// refuseDownload answers a browser with a page and everything else with the usual JSON.
func refuseDownload(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Retry-After", "30")
	w.Header().Set("Cache-Control", "no-store")
	if !strings.Contains(r.Header.Get("Accept"), "text/html") {
		fail(w, http.StatusTooManyRequests, oneDownloadMessage)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(http.StatusTooManyRequests)
	io.WriteString(w, `<!DOCTYPE html>
<html lang="en">
<head>
    <meta charset="UTF-8">
    <meta name="viewport" content="width=device-width, initial-scale=1">
    <meta name="robots" content="noindex">
    <title>One download at a time · GT Mod Manager</title>
    <link rel="stylesheet" href="/static/css/style.css">
</head>
<body>
<main class="mod-page">
    <section class="hero">
        <h1>One download at a time</h1>
        <p>`+oneDownloadMessage+`</p>
        <p>Not downloading anything? Someone who shares your internet connection may be, which is common on mobile networks. Try again in a few minutes.</p>
        <p><a href="/mod-manager">Back to the mods</a></p>
    </section>
</main>
</body>
</html>
`)
}

// countingWriter counts what a download sends. With a transfer it also keeps that transfer's place, and gives up on a
// visitor who takes nothing.
type countingWriter struct {
	http.ResponseWriter
	transfer *transfer
	status   int
	sent     int64
	deadline time.Time
}

func (w *countingWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func (w *countingWriter) WriteHeader(status int) {
	if w.status == 0 {
		w.status = status
	}
	w.ResponseWriter.WriteHeader(status)
}

func (w *countingWriter) Write(p []byte) (int, error) {
	if w.status == 0 {
		w.status = http.StatusOK
	}
	if t := w.transfer; t != nil {
		if t.replaced.Load() {
			return 0, errDownloadReplaced
		}
		if now := time.Now(); w.deadline.Sub(now) < downloadWriteTimeout-10*time.Second {
			w.deadline = now.Add(downloadWriteTimeout)
			http.NewResponseController(w.ResponseWriter).SetWriteDeadline(w.deadline)
		}
	}
	n, err := w.ResponseWriter.Write(p)
	w.sent += int64(n)
	if w.transfer != nil && n > 0 {
		w.transfer.moved.Store(time.Now().UnixNano())
	}
	return n, err
}

// result is whether all of the answer went out.
func (w *countingWriter) result() string {
	if want := w.Header().Get("Content-Length"); want != "" && want == strconv.FormatInt(w.sent, 10) {
		return analytics.DownloadComplete
	}
	return analytics.DownloadPartial
}

// reachedEnd is whether the answer finished a file: all of it, or the last part of a download that was resumed.
func (w *countingWriter) reachedEnd(size int64) bool {
	if w.result() != analytics.DownloadComplete {
		return false
	}
	return w.status == http.StatusOK || strings.HasSuffix(w.Header().Get("Content-Range"), fmt.Sprintf("-%d/%d", size-1, size))
}
