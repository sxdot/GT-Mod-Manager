package api

import (
	"bytes"
	"database/sql"
	"image"
	"image/color"
	"image/draw"
	"image/jpeg"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"gtmodmanager/server/internal/database"
)

func TestThumbnail(t *testing.T) {
	dir := t.TempDir()
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	picture := image.NewRGBA(image.Rect(0, 0, 1000, 500))
	draw.Draw(picture, picture.Bounds(), image.NewUniform(color.RGBA{200, 40, 40, 255}), image.Point{}, draw.Src)
	var file bytes.Buffer
	if err := jpeg.Encode(&file, picture, nil); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(dir, "mods"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "mods", "upload-1.jpg"), file.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(testSchema + database.VersionPresentationSchema); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`
		INSERT INTO users(id,username,email,password_hash,role) VALUES(1,'a','a','x','contributor');
		INSERT INTO mods(id,user_id,name,slug,game,category,status) VALUES(1,1,'A','a','gt4r','cars','approved');
		INSERT INTO mod_versions(id,mod_id,version,filename,storage_path,size_bytes,sha256,status) VALUES(1,1,'1.0','a.zip','mods/upload-1.zip',4,'a','approved');
		INSERT INTO version_presentation VALUES(1,'','mods/upload-1.jpg',?)`, file.Len()); err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	(&DownloadAPI{Auth: &AuthAPI{DB: db}, DB: db, DataDir: dir}).RegisterRoutes(mux)
	get := func(path, etag string, want int) *httptest.ResponseRecorder {
		t.Helper()
		w, r := httptest.NewRecorder(), httptest.NewRequest("GET", path, nil)
		r.Header.Set("If-None-Match", etag)
		mux.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("%s: got %d want %d: %s", path, w.Code, want, w.Body)
		}
		return w
	}
	const path = "/api/v1/versions/1/thumbnail"
	w := get(path, "", 200)
	small, err := jpeg.Decode(w.Body)
	if err != nil || small.Bounds().Dx() != 240 || small.Bounds().Dy() != 120 {
		t.Fatalf("thumbnail %v, %v", small, err)
	}
	if r, g, _, _ := small.At(100, 60).RGBA(); r>>8 < 190 || g>>8 > 50 {
		t.Fatalf("wrong colour: %d %d", r>>8, g>>8)
	}
	get(path, w.Header().Get("ETag"), 304)
	get("/api/v1/versions/2/thumbnail", "", 404)
	if _, err := db.Exec(`INSERT INTO mod_editor_state(mod_id,hidden) VALUES(1,1)`); err != nil {
		t.Fatal(err)
	}
	get(path, "", 404) // private, though already in the cache
}
