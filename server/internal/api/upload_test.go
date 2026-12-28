package api

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"image"
	"image/jpeg"
	"image/png"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"gtmodmanager/server/internal/auth"
	"gtmodmanager/server/internal/database"
	"gtmodmanager/server/internal/storage"
	"gtmodmanager/server/internal/web"

	_ "modernc.org/sqlite"
)

const testSchema = `
CREATE TABLE users (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	username TEXT NOT NULL UNIQUE,
	email TEXT NOT NULL UNIQUE,
	password_hash TEXT NOT NULL,
	role TEXT NOT NULL,
	moderator INTEGER NOT NULL DEFAULT 0
);

CREATE TABLE sessions (
	token_hash TEXT PRIMARY KEY,
	user_id INTEGER NOT NULL REFERENCES users(id),
	expires_at DATETIME NOT NULL
);

CREATE TABLE mods (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	user_id INTEGER NOT NULL REFERENCES users(id),
	name TEXT NOT NULL,
	slug TEXT NOT NULL,
	description TEXT NOT NULL DEFAULT '',
	game TEXT NOT NULL,
	category TEXT NOT NULL,
	status TEXT NOT NULL DEFAULT 'pending',
	UNIQUE(game, slug)
);

CREATE TABLE mod_versions (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	mod_id INTEGER NOT NULL REFERENCES mods(id),
	version TEXT NOT NULL,
	filename TEXT NOT NULL,
	storage_path TEXT NOT NULL UNIQUE,
	size_bytes INTEGER NOT NULL,
	sha256 TEXT NOT NULL,
	changelog TEXT NOT NULL DEFAULT '',
	status TEXT NOT NULL DEFAULT 'pending',
	UNIQUE(mod_id, version)
);
` + database.CMSSchema

func makeUploadZIP(t *testing.T, name string) []byte {
	t.Helper()

	var buffer bytes.Buffer
	writer := zip.NewWriter(&buffer)

	entry, err := writer.Create(name)
	if err != nil {
		t.Fatal(err)
	}

	if _, err := entry.Write([]byte("test modification data")); err != nil {
		t.Fatal(err)
	}

	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}

	return buffer.Bytes()
}

func TestUploadIntegration(t *testing.T) {
	ctx := context.Background()
	dataDir := t.TempDir()

	db, err := sql.Open(
		"sqlite",
		filepath.Join(dataDir, "test.db"),
	)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	db.SetMaxOpenConns(1)

	if _, err := db.Exec(testSchema + database.VersionPresentationSchema + database.PCSX2Schema); err != nil {
		t.Fatal(err)
	}

	userID, err := database.CreateUser(
		ctx, db,
		"testuser",
		"test@example.com",
		"unused-test-password-hash",
		"contributor",
	)
	if err != nil {
		t.Fatal(err)
	}

	token, tokenHash, err := auth.GenerateSessionToken()
	if err != nil {
		t.Fatal(err)
	}

	err = database.CreateSession(
		ctx, db, userID, tokenHash,
		time.Now().Add(time.Hour),
	)
	if err != nil {
		t.Fatal(err)
	}

	authAPI, err := NewAuthAPI(
		db, "https://gtmods.example.com",
	)
	if err != nil {
		t.Fatal(err)
	}

	manager, err := storage.New(
		dataDir,
		1024*1024,
		10*1024*1024,
		0,
		2,
	)
	if err != nil {
		t.Fatal(err)
	}

	api := &UploadAPI{
		Auth:    authAPI,
		Storage: manager,
	}

	mux := http.NewServeMux()
	api.RegisterRoutes(mux)
	downloads := &DownloadAPI{DB: db, DataDir: dataDir}
	downloads.RegisterRoutes(mux)
	(&ModerationAPI{Auth: authAPI, Downloads: downloads}).RegisterRoutes(mux)
	if err := web.RegisterRoutes(mux, db, authAPI.SessionUser); err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(mux)
	defer server.Close()
	client := server.Client()
	client.Timeout = 5 * time.Second

	validZIP := makeUploadZIP(t, "textures/test.png")
	unsafeZIP := makeUploadZIP(t, "../outside.txt")

	const origin = "https://gtmods.example.com"

	const uploadPath = "/api/v1/mods/upload"
	metadata := func(slug, game string) []byte {
		data, err := json.Marshal(uploadMetadata{
			Name: "Test Texture Pack", Slug: slug, Game: game,
			Category: "textures", Version: "1.0.0",
			Description: "Integration test", Changelog: "Initial release",
		})
		if err != nil {
			t.Fatal(err)
		}
		return data
	}

	pictureLengths := "" // for more than one picture
	sendWithImage := func(path string, prefix, screenshot, body []byte, session, origin, contentType string) (int, string) {
		t.Helper()
		req, err := http.NewRequest(http.MethodPost, server.URL+path, bytes.NewReader(bytes.Join([][]byte{prefix, screenshot, body}, nil)))
		if err != nil {
			t.Fatal(err)
		}

		req.Header.Set("Content-Type", contentType)
		req.Header.Set("X-GTMods-Metadata-Length", strconv.Itoa(len(prefix)))
		if len(screenshot) > 0 {
			req.Header.Set("X-GTMods-Screenshot-Length", strconv.Itoa(len(screenshot)))
			if pictureLengths != "" {
				req.Header.Set("X-GTMods-Screenshot-Length", pictureLengths)
			}
		}
		req.Header.Set("X-GTMods-Upload", "1")
		req.Header.Set("Origin", origin)

		if session != "" {
			req.AddCookie(&http.Cookie{
				Name:  cookieName,
				Value: session,
			})
		}

		res, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		data, err := io.ReadAll(res.Body)
		if err != nil {
			t.Fatal(err)
		}
		return res.StatusCode, string(data)
	}

	send := func(path string, prefix, body []byte, session, origin, contentType string) (int, string) {
		t.Helper()
		return sendWithImage(path, prefix, nil, body, session, origin, contentType)
	}

	submit := func(slug, game string, body []byte, session, origin, contentType string) (int, string) {
		t.Helper()
		return send(uploadPath, metadata(slug, game), body, session, origin, contentType)
	}

	cases := []struct {
		name        string
		slug        string
		game        string
		body        []byte
		session     string
		origin      string
		contentType string
		expected    int
	}{
		{
			"Unauthenticated", "no-auth", "gt4r",
			validZIP, "", origin,
			uploadContentType, 401,
		},
		{
			"InvalidSession", "bad-session", "gt4r",
			validZIP, "invalid-token", origin,
			uploadContentType, 401,
		},
		{
			"InvalidOrigin", "bad-origin", "gt4r",
			validZIP, token, "https://other.example.com",
			uploadContentType, 403,
		},
		{
			"InvalidGame", "bad-game", "gt5r",
			validZIP, token, origin,
			uploadContentType, 400,
		},
		{
			"InvalidSlug", "../bad-slug", "gt4r",
			validZIP, token, origin,
			uploadContentType, 400,
		},
		{
			"InvalidContentType", "bad-type", "gt4r",
			validZIP, token, origin,
			"text/plain", 415,
		},
		{
			"InvalidArchive", "bad-archive", "gt4r",
			[]byte("not a ZIP"), token, origin,
			uploadContentType, 422,
		},
		{
			"UnsafeArchive", "unsafe-archive", "gt4r",
			unsafeZIP, token, origin,
			uploadContentType, 422,
		},
		{
			"OversizedArchive", "large-archive", "gt4r",
			make([]byte, 1024*1024+1), token, origin,
			uploadContentType, 413,
		},
		{
			"SuccessfulUpload", "test-textures", "gt4r",
			validZIP, token, origin,
			uploadContentType, 201,
		},
		{
			"DuplicateMod", "test-textures", "gt4r",
			validZIP, token, origin,
			uploadContentType, 409,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			status, body := submit(
				tc.slug, tc.game, tc.body,
				tc.session, tc.origin, tc.contentType,
			)

			if status != tc.expected {
				t.Fatalf(
					"expected HTTP %d, got %d: %s",
					tc.expected,
					status,
					body,
				)
			}

			files, err := os.ReadDir(
				filepath.Join(dataDir, "uploads"),
			)
			if err != nil {
				t.Fatal(err)
			}

			if len(files) != 0 {
				t.Fatal("temporary upload files were not cleaned up")
			}
		})
	}

	t.Run("InterruptedAndConcurrent", func(t *testing.T) {
		address := strings.TrimPrefix(server.URL, "http://")
		start := func(slug string) *net.TCPConn {
			t.Helper()
			connection, err := net.DialTimeout("tcp", address, 5*time.Second)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { connection.Close() })
			socket := connection.(*net.TCPConn)
			err = socket.SetDeadline(time.Now().Add(5 * time.Second))
			if err != nil {
				t.Fatal(err)
			}
			prefix := metadata(slug, "gt4r")
			_, err = fmt.Fprintf(socket,
				"POST %s HTTP/1.1\r\nHost: %s\r\nConnection: close\r\nOrigin: %s\r\nCookie: %s=%s\r\nContent-Type: %s\r\nX-GTMods-Upload: 1\r\nX-GTMods-Metadata-Length: %d\r\nContent-Length: %d\r\n\r\n%s",
				uploadPath, address, origin, cookieName, token, uploadContentType, len(prefix), len(prefix)+len(validZIP), prefix)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := socket.Write(validZIP[:1]); err != nil {
				t.Fatal(err)
			}
			return socket
		}
		waitForUploads := func(want int) {
			t.Helper()
			deadline := time.Now().Add(5 * time.Second)
			for {
				files, err := os.ReadDir(filepath.Join(dataDir, "uploads"))
				if err != nil {
					t.Fatal(err)
				}
				if len(files) == want {
					return
				}
				if time.Now().After(deadline) {
					t.Fatalf("expected %d temporary files, got %d", want, len(files))
				}
				time.Sleep(5 * time.Millisecond)
			}
		}

		first := start("interrupted-first")
		second := start("interrupted-second")
		waitForUploads(2)
		if status, body := submit("no-slot", "gt4r", validZIP, token, origin, uploadContentType); status != 503 {
			t.Fatalf("expected HTTP 503 at concurrency limit, got %d: %s", status, body)
		}
		first.Close()
		second.Close()
		waitForUploads(0)
		// Invalid ZIP reaches verification only after successfully reserving a slot.
		if status, body := submit("after-interrupt", "gt4r", []byte("invalid ZIP"), token, origin, uploadContentType); status != 422 {
			t.Fatalf("expected HTTP 422 after slot recovery, got %d: %s", status, body)
		}
	})

	t.Run("DatabaseRecords", func(t *testing.T) {
		var mods, versions int

		if err := db.QueryRow(
			"SELECT COUNT(*) FROM mods",
		).Scan(&mods); err != nil {
			t.Fatal(err)
		}

		if err := db.QueryRow(
			"SELECT COUNT(*) FROM mod_versions",
		).Scan(&versions); err != nil {
			t.Fatal(err)
		}

		if mods != 1 || versions != 1 {
			t.Fatalf(
				"expected one mod and one version, got %d and %d",
				mods, versions,
			)
		}

		var status, versionStatus, checksum, storedPath string
		var size int64

		err := db.QueryRow(`
			SELECT mods.status, mod_versions.status,
			       mod_versions.sha256,
			       mod_versions.storage_path,
			       mod_versions.size_bytes
			FROM mods
			JOIN mod_versions ON mods.id = mod_versions.mod_id
		`).Scan(
			&status, &versionStatus,
			&checksum, &storedPath, &size,
		)

		if err != nil {
			t.Fatal(err)
		}

		if status != "pending" || versionStatus != "pending" {
			t.Fatal("mod was published without approval")
		}

		expectedHash := sha256.Sum256(validZIP)

		if checksum != hex.EncodeToString(expectedHash[:]) {
			t.Fatal("incorrect SHA-256 checksum")
		}

		if size != int64(len(validZIP)) {
			t.Fatal("incorrect stored archive size")
		}

		data, err := os.ReadFile(
			filepath.Join(dataDir, storedPath),
		)
		if err != nil {
			t.Fatal(err)
		}

		if !bytes.Equal(data, validZIP) {
			t.Fatal("stored archive differs from original")
		}
	})

	t.Run("StorageCleanup", func(t *testing.T) {
		files, err := os.ReadDir(
			filepath.Join(dataDir, "mods"),
		)
		if err != nil {
			t.Fatal(err)
		}

		if len(files) != 1 {
			t.Fatalf("expected one stored archive, got %d", len(files))
		}

		used, err := manager.UsedBytes()
		if err != nil {
			t.Fatal(err)
		}

		if used != int64(len(validZIP)) {
			t.Fatal("incorrect repository storage usage")
		}
	})
	t.Run("NewVersionOfExistingMod", func(t *testing.T) {
		if _, err := db.Exec("UPDATE mods SET status='approved'; UPDATE mod_versions SET status='approved'"); err != nil {
			t.Fatal(err)
		}
		otherID, err := database.CreateUser(ctx, db, "another-user", "other@example.com", "unused", "contributor")
		if err != nil {
			t.Fatal(err)
		}
		otherToken, otherHash, err := auth.GenerateSessionToken()
		if err != nil {
			t.Fatal(err)
		}
		if err := database.CreateSession(ctx, db, otherID, otherHash, time.Now().Add(time.Hour)); err != nil {
			t.Fatal(err)
		}
		const path = "/api/v1/mods/1/versions"
		const prefix = `{"version":"1.1","changelog":"Updated textures"}`
		check := func(path, prefix, session string, want int) {
			t.Helper()
			if status, body := send(path, []byte(prefix), validZIP, session, origin, uploadContentType); status != want {
				t.Fatalf("want HTTP %d, got %d: %s", want, status, body)
			}
		}
		check(path, prefix, otherToken, 404)
		check("/api/v1/mods/999/versions", prefix, token, 404)
		check(path, `{"version":"1.1","name":"Changed title"}`, token, 400)
		check(path, `{"version":"1.0.0"}`, token, 409)
		check(path, prefix, token, 201)
		check(path, prefix, token, 409)

		var modStatus, versionStatus, changelog string
		var count int
		if err := db.QueryRow("SELECT count(*) FROM mods").Scan(&count); err != nil || count != 1 {
			t.Fatalf("want one mod, got %d: %v", count, err)
		}
		err = db.QueryRow(`
			SELECT mods.status, mod_versions.status, mod_versions.changelog
			FROM mods JOIN mod_versions ON mods.id = mod_versions.mod_id
			WHERE version = '1.1'
		`).Scan(&modStatus, &versionStatus, &changelog)
		if err != nil || modStatus != "approved" || versionStatus != "pending" || changelog != "Updated textures" {
			t.Fatalf("unexpected update result %q %q %q: %v", modStatus, versionStatus, changelog, err)
		}
		for _, test := range []struct{ id, status int }{{1, 200}, {2, 404}} {
			res, err := client.Get(fmt.Sprintf("%s/api/v1/versions/%d/download", server.URL, test.id))
			if err != nil {
				t.Fatal(err)
			}
			res.Body.Close()
			if res.StatusCode != test.status {
				t.Errorf("version %d: want HTTP %d, got %d", test.id, test.status, res.StatusCode)
			}
		}
	})

	t.Run("VersionPresentation", func(t *testing.T) {
		const path = "/api/v1/mods/1/versions"
		const prefix = `{"version":"1.2","license":"MIT <example>"}`
		var screenshot, wide bytes.Buffer
		if err := png.Encode(&wide, image.NewRGBA(image.Rect(0, 0, 16, 6))); err != nil {
			t.Fatal(err)
		}
		if err := png.Encode(&screenshot, image.NewRGBA(image.Rect(0, 0, 8, 6))); err != nil {
			t.Fatal(err)
		}
		if status, body := sendWithImage(path, []byte(prefix), []byte("<svg/>"), validZIP, token, origin, uploadContentType); status != 422 {
			t.Fatalf("expected invalid image rejection, got %d: %s", status, body)
		}
		pictureLengths = "1,1,1,1,1,1"
		if status, body := sendWithImage(path, []byte(prefix), []byte("sixpic"), validZIP, token, origin, uploadContentType); status != 400 {
			t.Fatalf("expected six pictures to be refused, got %d: %s", status, body)
		}
		pictureLengths = fmt.Sprintf("%d,%d", screenshot.Len(), wide.Len())
		both := append(bytes.Clone(screenshot.Bytes()), wide.Bytes()...)
		status, body := sendWithImage(path, []byte(prefix), both, validZIP, token, origin, uploadContentType)
		pictureLengths = ""
		if status != 201 {
			t.Fatalf("expected version with screenshot, got %d: %s", status, body)
		}
		var result struct {
			ID int64 `json:"version_id"`
		}
		if err := json.Unmarshal([]byte(body), &result); err != nil || result.ID < 1 {
			t.Fatalf("missing version ID: %s: %v", body, err)
		}

		adminID, err := database.CreateUser(ctx, db, "reviewer", "reviewer@example.com", "unused", "admin")
		if err != nil {
			t.Fatal(err)
		}
		adminToken, adminHash, err := auth.GenerateSessionToken()
		if err != nil {
			t.Fatal(err)
		}
		if err := database.CreateSession(ctx, db, adminID, adminHash, time.Now().Add(time.Hour)); err != nil {
			t.Fatal(err)
		}
		public := fmt.Sprintf("/api/v1/versions/%d/screenshot", result.ID)
		admin := fmt.Sprintf("/api/v1/admin/submissions/%d/screenshot", result.ID)
		wantWidth := 8
		check := func(path string, session string, want int) {
			t.Helper()
			req, err := http.NewRequest("GET", server.URL+path, nil)
			if err != nil {
				t.Fatal(err)
			}
			if session != "" {
				req.AddCookie(&http.Cookie{Name: cookieName, Value: session})
			}
			res, err := client.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			defer res.Body.Close()
			if res.StatusCode != want {
				t.Fatalf("wanted %d from %s, got %d", want, path, res.StatusCode)
			}
			if want == 200 {
				cfg, err := jpeg.DecodeConfig(res.Body)
				if err != nil || cfg.Width != wantWidth || cfg.Height != 6 || res.Header.Get("Content-Type") != "image/jpeg" {
					t.Fatalf("expected normalized JPEG, got %+v: %v", cfg, err)
				}
			}
		}
		check(public, "", 404)
		check(admin, token, 403)
		check(admin, adminToken, 200)
		if _, err := db.Exec("UPDATE mod_versions SET status='approved' WHERE id=?", result.ID); err != nil {
			t.Fatal(err)
		}
		check(public, "", 200)
		check(admin, adminToken, 404)
		wantWidth = 16
		check(public+"?picture=2", "", 200)
		check(public+"?picture=3", "", 404)
		check(public+"?picture=x", "", 404)
		res, err := client.Get(server.URL + "/mods/gt4r/test-textures")
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		page, err := io.ReadAll(res.Body)
		if err != nil || !strings.Contains(string(page), "MIT &lt;example&gt;") || !strings.Contains(string(page), public+"?picture=2") || !strings.Contains(string(page), "gallery-next") {
			t.Fatalf("public mod page missing escaped license or screenshot: %v", err)
		}
	})

	t.Run("PCSX2Version", func(t *testing.T) {
		const path = "/api/v1/mods/1/versions"
		const prefix = `{"version":"1.3","packageFormat":"pcsx2"}`
		if status, _ := send(path, []byte(prefix), validZIP, token, origin, uploadContentType); status != 422 {
			t.Fatalf("invalid PCSX2 layout got HTTP %d", status)
		}
		pack := makeUploadZIP(t, "SCUS-97436/replacements/example.png")
		status, body := send(path, []byte(prefix), pack, token, origin, uploadContentType)
		if status != 201 {
			t.Fatalf("PCSX2 upload got %d: %s", status, body)
		}
		var includesDumps bool
		if err := db.QueryRow("SELECT includes_dumps FROM version_pcsx2").Scan(&includesDumps); err != nil || includesDumps {
			t.Fatalf("unexpected PCSX2 flag: %t %v", includesDumps, err)
		}
	})

	t.Run("AutoApprovedUser", func(t *testing.T) {
		trustedID, err := database.CreateUser(ctx, db, "Trusted", "trusted@example.com", "unused-test-password-hash", "contributor")
		if err != nil {
			t.Fatal(err)
		}
		trustedToken, trustedHash, err := auth.GenerateSessionToken()
		if err != nil {
			t.Fatal(err)
		}
		if err := database.CreateSession(ctx, db, trustedID, trustedHash, time.Now().Add(time.Hour)); err != nil {
			t.Fatal(err)
		}
		api.AutoApprove = ParseUsernameList(" trusted ,")
		defer func() { api.AutoApprove = nil }()

		statuses := func(versionID int64) (string, string) {
			t.Helper()
			var modStatus, versionStatus string
			if err := db.QueryRow(`SELECT m.status, v.status FROM mod_versions v JOIN mods m ON m.id = v.mod_id WHERE v.id = ?`,
				versionID).Scan(&modStatus, &versionStatus); err != nil {
				t.Fatal(err)
			}
			return modStatus, versionStatus
		}
		var result struct {
			Status    string `json:"status"`
			ModID     int64  `json:"mod_id"`
			VersionID int64  `json:"version_id"`
		}

		status, body := submit("trusted-pack", "gt3r", validZIP, trustedToken, origin, uploadContentType)
		if status != 201 || json.Unmarshal([]byte(body), &result) != nil || result.Status != "approved" {
			t.Fatalf("trusted upload got %d: %s", status, body)
		}
		if m, v := statuses(result.VersionID); m != "approved" || v != "approved" {
			t.Fatalf("trusted upload stored as mod=%s version=%s", m, v)
		}

		status, body = send(fmt.Sprintf("/api/v1/mods/%d/versions", result.ModID),
			[]byte(`{"version":"2.0.0"}`), validZIP, trustedToken, origin, uploadContentType)
		if status != 201 || json.Unmarshal([]byte(body), &result) != nil || result.Status != "approved" {
			t.Fatalf("trusted version upload got %d: %s", status, body)
		}
		if m, v := statuses(result.VersionID); m != "approved" || v != "approved" {
			t.Fatalf("trusted version stored as mod=%s version=%s", m, v)
		}

		status, body = submit("untrusted-pack", "gt3r", validZIP, token, origin, uploadContentType)
		if status != 201 || json.Unmarshal([]byte(body), &result) != nil || result.Status != "pending" {
			t.Fatalf("ordinary upload got %d: %s", status, body)
		}
		if m, v := statuses(result.VersionID); m != "pending" || v != "pending" {
			t.Fatalf("ordinary upload stored as mod=%s version=%s", m, v)
		}
	})

	// Windows PowerShell's Compress-Archive writes "\" between folders,
	// which used to be rejected as "unsafe archive path" (bmw_m6_gt3.zip).
	t.Run("BackslashSeparatorsNormalized", func(t *testing.T) {
		var buffer bytes.Buffer
		writer := zip.NewWriter(&buffer)
		for _, name := range []string{"cars\\", "cars\\bmw_m6_gt3_18.ini", "models\\bmw_m6_gt3.glb", "mod.ini"} {
			entry, err := writer.CreateHeader(&zip.FileHeader{Name: name, Method: zip.Deflate})
			if err != nil {
				t.Fatal(err)
			}
			if !strings.HasSuffix(name, "\\") {
				entry.Write([]byte("data for " + name))
			}
		}
		if err := writer.Close(); err != nil {
			t.Fatal(err)
		}

		status, body := submit("backslash-pack", "gt3r", buffer.Bytes(), token, origin, uploadContentType)
		if status != 201 {
			t.Fatalf("backslash ZIP got %d: %s", status, body)
		}
		var result struct {
			VersionID int64 `json:"version_id"`
		}
		if err := json.Unmarshal([]byte(body), &result); err != nil {
			t.Fatal(err)
		}
		var checksum, storedPath string
		var size int64
		if err := db.QueryRow("SELECT sha256, storage_path, size_bytes FROM mod_versions WHERE id = ?",
			result.VersionID).Scan(&checksum, &storedPath, &size); err != nil {
			t.Fatal(err)
		}
		data, err := os.ReadFile(filepath.Join(dataDir, storedPath))
		if err != nil {
			t.Fatal(err)
		}
		sum := sha256.Sum256(data)
		if checksum != hex.EncodeToString(sum[:]) || size != int64(len(data)) {
			t.Fatal("stored checksum or size does not describe the normalized archive")
		}
		stored, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
		if err != nil {
			t.Fatal(err)
		}
		var names []string
		for _, f := range stored.File {
			names = append(names, f.Name)
		}
		if got := strings.Join(names, ","); got != "cars/,cars/bmw_m6_gt3_18.ini,models/bmw_m6_gt3.glb,mod.ini" {
			t.Fatalf("stored names %s", got)
		}
	})

	t.Run("RejectionNamesRuleAndEntry", func(t *testing.T) {
		status, body := submit("traversal-pack", "gt3r", makeUploadZIP(t, "mod\\..\\..\\outside.txt"), token, origin, uploadContentType)
		if status != 422 || !strings.Contains(body, "outside.txt") || !strings.Contains(body, `\"..\" path component`) {
			t.Fatalf("traversal got %d: %s", status, body)
		}
	})
}
