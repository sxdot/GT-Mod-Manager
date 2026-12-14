package web

import (
	"context"
	"encoding/json"
	"log"
	"net/http"
	"regexp"
	"sync"
	"time"
)

const specIIReleasesAPI = "https://api.github.com/repos/sxdot/GT4-SpecII-Revisited/releases?per_page=1"

var specIIVersionPattern = regexp.MustCompile(`\d+\.\d+\.\d+`)

type specIIReleaseWatcher struct {
	mu      sync.RWMutex
	version string
	client  *http.Client
}

func newSpecIIReleaseWatcher() *specIIReleaseWatcher {
	return &specIIReleaseWatcher{client: &http.Client{Timeout: 5 * time.Second}}
}

func (w *specIIReleaseWatcher) run(ctx context.Context) {
	w.refresh(ctx)
	ticker := time.NewTicker(10 * time.Minute)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			w.refresh(ctx)
		}
	}
}

func (w *specIIReleaseWatcher) refresh(ctx context.Context) {
	ctx, cancel := context.WithTimeout(ctx, 6*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, specIIReleasesAPI, nil)
	if err != nil {
		log.Printf("SpecII release lookup: %v", err)
		return
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "gtmods-site")
	resp, err := w.client.Do(req)
	if err != nil {
		log.Printf("SpecII release lookup: %v", err)
		return
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		log.Printf("SpecII release lookup: GitHub returned %s", resp.Status)
		return
	}
	var releases []struct {
		TagName string `json:"tag_name"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&releases); err != nil {
		log.Printf("SpecII release lookup: decode: %v", err)
		return
	}
	if len(releases) == 0 {
		log.Printf("SpecII release lookup: no published releases found")
		return
	}
	version := specIIVersionPattern.FindString(releases[0].TagName)
	if version == "" {
		log.Printf("SpecII release lookup: tag %q has no semantic version", releases[0].TagName)
		return
	}
	w.mu.Lock()
	w.version = version
	w.mu.Unlock()
}

func (w *specIIReleaseWatcher) current() string {
	w.mu.RLock()
	defer w.mu.RUnlock()
	return w.version
}

func (w *specIIReleaseWatcher) writeVersion(wr http.ResponseWriter) {
	wr.Header().Set("Cache-Control", "no-store")
	wr.Header().Set("Content-Type", "application/json")
	wr.Header().Set("X-Content-Type-Options", "nosniff")
	if err := json.NewEncoder(wr).Encode(map[string]string{"version": w.current()}); err != nil {
		log.Printf("Write SpecII release version: %v", err)
	}
}
