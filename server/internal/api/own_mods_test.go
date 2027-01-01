package api

import (
	"bytes"
	"context"
	"encoding/json"
	"image"
	"image/png"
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
)

func TestOwnersEditAndDeleteTheirMods(t *testing.T) {
	ctx, dir := context.Background(), t.TempDir()
	db, err := database.Open(filepath.Join(dir, "own.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	if _, err = db.Exec(testSchema + database.VersionPresentationSchema + database.PCSX2Schema + `
		ALTER TABLE mods ADD COLUMN updated_at DATETIME;
		CREATE TABLE moderation_decisions (version_id INTEGER PRIMARY KEY REFERENCES mod_versions(id));` +
		database.ModerationFeedbackSchema); err != nil {
		t.Fatal(err)
	}
	session := func(name string) string {
		id, err := database.CreateUser(ctx, db, name, name+"@example.com", "unused", "contributor")
		if err != nil {
			t.Fatal(err)
		}
		token, hash, err := auth.GenerateSessionToken()
		if err != nil {
			t.Fatal(err)
		}
		if err = database.CreateSession(ctx, db, id, hash, time.Now().Add(time.Hour)); err != nil {
			t.Fatal(err)
		}
		return token
	}
	owner, other := session("owner"), session("other")
	if _, err = db.Exec(`
		INSERT INTO mods(id,user_id,name,slug,game,category,status) VALUES
			(1,1,'Mine','mine','gt4r','textures','approved'),(2,2,'Theirs','theirs','gt4r','cars','approved');
		INSERT INTO mod_versions(id,mod_id,version,filename,storage_path,size_bytes,sha256,status) VALUES
			(1,1,'1.0','mine.zip','mods/upload-1.zip',4,'a','approved'),
			(2,1,'1.1','mine.zip','mods/upload-2.zip',4,'b','pending'),
			(3,2,'1.0','theirs.zip','mods/upload-3.zip',4,'c','approved');
		INSERT INTO version_presentation VALUES(1,'MIT','mods/upload-1.jpg',4);
		INSERT INTO mod_editor_state(mod_id,hidden) VALUES(1,1);`); err != nil {
		t.Fatal(err)
	}
	manager, err := storage.New(dir, 1<<20, 1<<30, 0, 1)
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"upload-1.zip", "upload-2.zip", "upload-3.zip", "upload-1.jpg"} {
		if err = os.WriteFile(filepath.Join(dir, "mods", name), []byte("data"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	const origin = "https://gtmods.example.com"
	mux := http.NewServeMux()
	(&UploadAPI{Auth: &AuthAPI{DB: db, PublicURL: origin}, Storage: manager}).RegisterRoutes(mux)
	send := func(method, path, token, from, metadata string, picture []byte, want int) string {
		t.Helper()
		r := httptest.NewRequest(method, path, bytes.NewReader(append([]byte(metadata), picture...)))
		if token != "" {
			r.AddCookie(&http.Cookie{Name: cookieName, Value: token})
		}
		r.Header.Set("Origin", from)
		r.Header.Set("X-GTMods-Edit", "1")
		r.Header.Set("Content-Type", "application/json")
		if method == "PUT" {
			r.Header.Set("Content-Type", uploadContentType)
			r.Header.Set("X-GTMods-Metadata-Length", strconv.Itoa(len(metadata)))
		}
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("%s %s: got %d want %d: %s", method, path, w.Code, want, w.Body.String())
		}
		return w.Body.String()
	}
	edit := func(revision int, version string, remove bool) string {
		b, _ := json.Marshal(map[string]any{"name": "New name", "description": "Line one\nline two", "category": "cars",
			"version": version, "changelog": "Notes", "license": "CC BY", "revision": revision, "remove_screenshot": remove})
		return string(b)
	}
	files := func() string {
		t.Helper()
		list, err := os.ReadDir(filepath.Join(dir, "mods"))
		if err != nil {
			t.Fatal(err)
		}
		names := []string{}
		for _, f := range list {
			names = append(names, f.Name())
		}
		return strings.Join(names, " ")
	}
	var encoded bytes.Buffer
	if err = png.Encode(&encoded, image.NewRGBA(image.Rect(0, 0, 8, 8))); err != nil {
		t.Fatal(err)
	}
	picture := encoded.Bytes()

	// Only the uploader sees or changes a mod, and only from this website.
	const path = "/api/v1/me/submissions/1"
	send("GET", path, "", origin, "", nil, 401)
	send("GET", path, other, origin, "", nil, 404)
	send("GET", path+"/screenshot", other, origin, "", nil, 404)
	send("PUT", path, "", origin, edit(0, "1.0", false), nil, 401)
	send("PUT", path, other, origin, edit(0, "1.0", false), picture, 404)
	send("PUT", path, owner, "https://evil.example", edit(0, "1.0", false), nil, 403)
	if got := send("GET", path+"/screenshot", owner, origin, "", nil, 200); got != "data" {
		t.Fatal(got)
	}

	// Refused edits change nothing and leave no files.
	send("PUT", path, owner, origin, edit(5, "1.0", false), picture, 409)
	send("PUT", path, owner, origin, edit(0, "1.1", false), picture, 409)
	send("PUT", path, owner, origin, edit(0, "bad version", false), nil, 400)
	send("PUT", path, owner, origin, strings.Replace(edit(0, "1.0", false), "cars", "nonsense", 1), nil, 400)
	send("PUT", path, owner, origin, edit(0, "1.0", false), []byte("not a picture"), 422)
	if got := files(); got != "upload-1.jpg upload-1.zip upload-2.zip upload-3.zip" {
		t.Fatal(got)
	}

	// Without a new picture the old one stays.
	send("PUT", path, owner, origin, edit(0, "1.0", false), nil, 200)
	var saved ownEdit
	if err = json.Unmarshal([]byte(send("GET", path, owner, origin, "", nil, 200)), &saved); err != nil {
		t.Fatal(err)
	}
	if saved.Name != "New name" || saved.Description != "Line one\nline two" || saved.Category != "cars" || saved.Changelog != "Notes" ||
		saved.License != "CC BY" || saved.Revision != 1 || !saved.HasScreenshot || saved.Status != "approved" || saved.Versions != 2 {
		t.Fatalf("%+v", saved)
	}
	var hidden bool
	if err = db.QueryRow(`SELECT hidden FROM mod_editor_state WHERE mod_id=1`).Scan(&hidden); err != nil || !hidden {
		t.Fatal("an edit made a private mod public", err)
	}

	// A new picture replaces the old file; removing it deletes the file.
	send("PUT", path, owner, origin, edit(1, "2.0", false), picture, 200)
	if got := send("GET", path+"/screenshot", owner, origin, "", nil, 200); !strings.HasPrefix(got, "\xff\xd8") {
		t.Fatal("the new picture is not a JPEG")
	}
	if got := files(); strings.Contains(got, "upload-1.jpg") || strings.Count(got, ".jpg") != 1 {
		t.Fatal(got)
	}
	send("PUT", path, owner, origin, edit(2, "2.0", true), nil, 200)
	send("GET", path+"/screenshot", owner, origin, "", nil, 404)
	// A version that never had a picture can get one, and stays pending.
	if got := send("PUT", "/api/v1/me/submissions/2", owner, origin, edit(3, "1.1", false), picture, 200); !strings.Contains(got, `"status":"pending"`) {
		t.Fatal(got)
	}

	// Up to five pictures, in the order asked for. Pictures are told apart by their width.
	sized := func(width int) []byte {
		var b bytes.Buffer
		if err := png.Encode(&b, image.NewRGBA(image.Rect(0, 0, width, 8))); err != nil {
			t.Fatal(err)
		}
		return b.Bytes()
	}
	const second = "/api/v1/me/submissions/2"
	arrange := func(revision int, choices string, want int, new ...[]byte) {
		t.Helper()
		send("PUT", second, owner, origin, strings.Replace(edit(revision, "1.1", false), "{", `{"pictures":[`+choices+`],`, 1), bytes.Join(new, nil), want)
	}
	size := func(b []byte) string { return `{"size":` + strconv.Itoa(len(b)) + `}` }
	widths := func(want ...int) {
		t.Helper()
		for i, width := range want {
			got, _, err := image.DecodeConfig(strings.NewReader(send("GET", second+"/screenshot?picture="+strconv.Itoa(i+1), owner, origin, "", nil, 200)))
			if err != nil || got.Width != width {
				t.Fatalf("picture %d is %d wide, want %d: %v", i+1, got.Width, width, err)
			}
		}
		send("GET", second+"/screenshot?picture="+strconv.Itoa(len(want)+1), owner, origin, "", nil, 404)
		if got := strings.Count(files(), ".jpg"); got != len(want) {
			t.Fatalf("%d picture files, want %d", got, len(want))
		}
	}
	a, b := sized(20), sized(30)
	arrange(4, `{"keep":1},`+size(a)+`,`+size(b), 200, a, b)
	widths(8, 20, 30)
	arrange(5, `{"keep":3},`+size(a)+`,{"keep":1}`, 200, a)
	widths(30, 20, 8)
	for _, bad := range []string{`{"keep":4}`, `{"keep":1},{"keep":1}`, `{}`, `{"keep":1,"size":5}`, size(a)} {
		arrange(6, bad, 400)
	}
	arrange(6, strings.TrimSuffix(strings.Repeat(size(a)+",", 6), ","), 400, a, a, a, a, a, a)
	arrange(6, size(a)+`,{"size":3}`, 422, a, []byte("bad"))
	widths(30, 20, 8)
	arrange(6, `{"keep":2},{"keep":3}`, 200)
	widths(20, 8)
	// An older page sends one picture for the first.
	send("PUT", second, owner, origin, edit(7, "1.1", false), b, 200)
	widths(30, 8)

	// Deleting removes every version and file of that mod only.
	const mod, good = "/api/v1/me/mods/1", `{"name":"New name","revision":8,"versions":2}`
	send("DELETE", mod, "", origin, good, nil, 401)
	send("DELETE", mod, other, origin, good, nil, 404)
	send("DELETE", mod, owner, "https://evil.example", good, nil, 403)
	send("DELETE", mod, owner, origin, `{"name":"New name","revision":3,"versions":2}`, nil, 409)
	send("DELETE", mod, owner, origin, `{"name":"New name","revision":8,"versions":1}`, nil, 409)
	send("DELETE", "/api/v1/me/mods/2", owner, origin, `{"name":"Theirs","revision":0,"versions":1}`, nil, 404)
	checkBuckets := inTwoBuckets(t, db, "mods/upload-1.zip", "mods/upload-2.zip", "mods/upload-3.zip")
	send("DELETE", mod, owner, origin, good, nil, 200)
	checkBuckets("mods/upload-3.zip")
	send("GET", path, owner, origin, "", nil, 404)
	if got := files(); got != "upload-3.zip" {
		t.Fatal(got)
	}
	var audits int
	if err = db.QueryRow(`SELECT COUNT(*) FROM catalog_audit WHERE entity='mod' AND entity_key='1' AND admin_id=1`).Scan(&audits); err != nil || audits != 9 {
		t.Fatal(audits, err)
	}
}
