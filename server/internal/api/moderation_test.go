package api

import (
	"context"
	"database/sql"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"gtmodmanager/server/internal/auth"
	"gtmodmanager/server/internal/database"
)

func TestModerationAndPublicDownload(t *testing.T) {
	dir := t.TempDir()
	db, err := sql.Open("sqlite", filepath.Join(dir, "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)

	_, err = db.Exec(testSchema + `
		ALTER TABLE mods ADD COLUMN updated_at DATETIME;
		CREATE TABLE moderation_decisions (
			version_id INTEGER PRIMARY KEY, admin_id INTEGER, decision TEXT
		);
	`)
	if err != nil {
		t.Fatal(err)
	}
	session := func(role string) string {
		t.Helper()
		ctx := context.Background()
		id, err := database.CreateUser(ctx, db, role, role+"@example.com", "unused", role)
		if err != nil {
			t.Fatal(err)
		}
		token, hash, err := auth.GenerateSessionToken()
		if err != nil {
			t.Fatal(err)
		}
		if err := database.CreateSession(ctx, db, id, hash, time.Now().Add(time.Hour)); err != nil {
			t.Fatal(err)
		}
		return token
	}
	contributor, admin := session("contributor"), session("admin")
	if _, err := db.Exec(`
		INSERT INTO mods (id, user_id, name, slug, game, category)
		VALUES (1, 1, 'Example', 'example', 'gt4r', 'textures'),
		       (2, 1, 'Another', 'another', 'gt3r', 'tracks');
		INSERT INTO mod_versions (id, mod_id, version, filename, storage_path, size_bytes, sha256)
		VALUES (1, 1, '1.2', 'example-1.2.zip', 'mods/upload-1.zip', 4, 'test'),
		       (2, 2, '1.0', 'another-1.0.zip', 'mods/upload-2.zip', 4, 'test');
	`); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(dir, "mods"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "mods", "upload-1.zip"), []byte("data"), 0600); err != nil {
		t.Fatal(err)
	}

	const origin = "https://gtmods.example.com"
	const queue = "/api/v1/admin/submissions"
	const public = "/api/v1/versions/1/download"
	downloads := &DownloadAPI{DB: db, DataDir: dir}
	adminAPI := &ModerationAPI{Auth: &AuthAPI{DB: db, PublicURL: origin}, Downloads: downloads}
	mux := http.NewServeMux()
	adminAPI.RegisterRoutes(mux)
	downloads.RegisterRoutes(mux)
	adminAPI.Auth.RegisterRoutes(mux)
	server := httptest.NewServer(mux)
	defer server.Close()
	client := server.Client()
	client.Timeout = 5 * time.Second

	check := func(method, path, token, requestOrigin, payload, byteRange string, want int) string {
		t.Helper()
		req, err := http.NewRequest(method, server.URL+path, strings.NewReader(payload))
		if err != nil {
			t.Fatal(err)
		}
		if token != "" {
			req.AddCookie(&http.Cookie{Name: cookieName, Value: token})
		}
		if method == http.MethodPost {
			req.Header.Set("X-GTMods-Moderation", "1")
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("Origin", requestOrigin)
		}
		if byteRange != "" {
			req.Header.Set("Range", byteRange)
		}
		res, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		body, err := io.ReadAll(res.Body)
		if err != nil {
			t.Fatal(err)
		}
		if res.StatusCode != want {
			t.Fatalf("%s %s got %d, want %d: %s", method, path, res.StatusCode, want, body)
		}
		return string(body)
	}

	check("GET", queue, "", "", "", "", 401)
	check("GET", queue, contributor, "", "", "", 403)
	check("GET", queue+"/1/download", contributor, "", "", "", 403)
	check("GET", queue+"/1/download", admin, "", "", "", 200)
	check("GET", public, "", "", "", "", 404)
	if body := check("GET", "/api/v1/mods", "", "", "", "", 200); strings.TrimSpace(body) != "[]" {
		t.Fatalf("pending version exposed in catalog: %s", body)
	}
	if body := check("GET", queue, admin, "", "", "", 200); !strings.Contains(body, "Example") {
		t.Fatalf("pending version missing from queue: %s", body)
	}

	const own = "/api/v1/me/submissions"
	check("GET", own, "", "", "", "", 401)
	if body := check("GET", own, admin, "", "", "", 200); !strings.Contains(body, "\"submissions\":[]") {
		t.Fatalf("another account's submissions were visible: %s", body)
	}
	if body := check("GET", own+"?before=2", contributor, "", "", "", 200); !strings.Contains(body, "\"status\":\"pending\"") || strings.Contains(body, "Another") {
		t.Fatalf("unexpected pending submission page: %s", body)
	}
	check("GET", own+"?before=-1", contributor, "", "", "", 400)

	const approval = `{"decision":"approved"}`
	check("POST", queue+"/1/decision", contributor, origin, approval, "", 403)
	check("POST", queue+"/1/decision", admin, "https://elsewhere.example", approval, "", 403)
	check("POST", queue+"/2/decision", admin, origin, approval, "", 409)
	check("POST", queue+"/2/decision", admin, origin, `{"decision":"rejected"}`, "", 200)
	check("POST", queue+"/1/decision", admin, origin, approval, "", 200)
	check("POST", queue+"/1/decision", admin, origin, approval, "", 409)
	check("GET", "/api/v1/versions/2/download", "", "", "", "", 404)
	if body := check("GET", public, "", "", "", "bytes=1-2", 206); body != "at" {
		t.Fatalf("unexpected public download range: %q", body)
	}
	if body := check("GET", "/api/v1/mods?q=example&game=gt4r", "", "", "", "", 200); !strings.Contains(body, "Example") {
		t.Fatalf("approved version missing from catalog: %s", body)
	}
	if body := check("GET", queue, admin, "", "", "", 200); !strings.Contains(body, `"submissions":[]`) {
		t.Fatalf("decided versions still in queue: %s", body)
	}
	if body := check("GET", own, contributor, "", "", "", 200); !strings.Contains(body, "\"status\":\"approved\"") || !strings.Contains(body, "\"status\":\"rejected\"") ||
		!strings.Contains(body, "\"download_available\":true") {
		t.Fatalf("expected submission history with both decisions: %s", body)
	}

	var auditCount int
	if err := db.QueryRow("SELECT COUNT(*) FROM moderation_decisions WHERE admin_id = 2").Scan(&auditCount); err != nil || auditCount != 2 {
		t.Fatalf("expected two recorded decisions, got %d: %v", auditCount, err)
	}
}
