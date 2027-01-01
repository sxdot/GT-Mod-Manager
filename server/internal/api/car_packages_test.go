package api

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"gtmodmanager/server/internal/database"
	"gtmodmanager/server/internal/storage"
)

func TestCarPackages(t *testing.T) {
	ctx, dir := context.Background(), t.TempDir()
	db, err := sql.Open("sqlite", filepath.Join(dir, "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := db.Exec(query, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec(testSchema + database.CarPackagesSchema + database.ModFoldersSchema + database.RemoteArchivesSchema)
	exec(`INSERT INTO users(id,username,email,password_hash,role) VALUES(1,'a','a@example.com','x','admin')`)
	var b bytes.Buffer
	z := zip.NewWriter(&b)
	for name, data := range map[string]string{"c/cars/c.ini": "[car]\nlabel=c\n[model]\nfile=models/c.glb\n", "c/models/c.glb": "body"} {
		f, _ := z.Create(name)
		f.Write([]byte(data))
	}
	z.Close()
	os.Mkdir(filepath.Join(dir, "mods"), 0o700)
	for id, status := range map[int]string{1: "approved", 2: "pending"} {
		key := filepath.Join("mods", status+".zip")
		if err := os.WriteFile(filepath.Join(dir, key), b.Bytes(), 0o600); err != nil {
			t.Fatal(err)
		}
		exec(`INSERT INTO mods(id,user_id,name,slug,game,category,status) VALUES(?,1,?,?,'gt4r','cars',?)`, id, status, status, status)
		exec(`INSERT INTO mod_versions(id,mod_id,version,filename,storage_path,size_bytes,sha256,status) VALUES(?,?,'1','c.zip',?,?,'',?)`, id, id, key, b.Len(), status)
	}
	a := &CarPackageAPI{DB: db, DataDir: dir}
	mux := http.NewServeMux()
	a.RegisterRoutes(mux)
	if err := a.Scan(ctx); err != nil {
		t.Fatal(err)
	}
	var sha string
	var count int
	if err := db.QueryRow(`SELECT sha256,(SELECT COUNT(*) FROM car_packages) FROM car_packages`).Scan(&sha, &count); err != nil || count != 1 {
		t.Fatal("one package of the approved version", count, err)
	}
	if err := a.ScanFolders(ctx); err != nil {
		t.Fatal(err)
	}
	var folders string
	if err := db.QueryRow(`SELECT folders,(SELECT COUNT(*) FROM version_folders) FROM version_folders WHERE version_id=1`).Scan(&folders, &count); err != nil ||
		count != 1 || !strings.Contains(folders, `"id":"c"`) || !strings.Contains(folders, `"cars":["c"]`) {
		t.Fatal("the folders of the approved version", count, folders, err)
	}
	get := func(name string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, httptest.NewRequest("GET", "/api/v1/car-packages/"+name, nil))
		return w
	}
	w := get(sha)
	sum := sha256.Sum256(w.Body.Bytes())
	if w.Code != 200 || hex.EncodeToString(sum[:]) != sha {
		t.Fatal("the package by its name", w.Code)
	}
	for _, name := range []string{"x", sha[:63] + "g", hex.EncodeToString(make([]byte, 32))} {
		if w := get(name); w.Code != 404 {
			t.Fatal(name, w.Code)
		}
	}
	// The same from R2.
	bucket := &fakeR2{objects: map[string][]byte{}}
	r2 := httptest.NewServer(bucket)
	defer r2.Close()
	remote, err := storage.NewR2(r2.URL, "bucket", "id", "secret")
	if err != nil {
		t.Fatal(err)
	}
	remotes := storage.Buckets{remote}
	whole := sha256.Sum256(b.Bytes())
	stored := database.RemoteArchive{StoredArchive: database.StoredArchive{VersionID: 1, Path: "mods/approved.zip", Size: int64(b.Len())}, SHA256: hex.EncodeToString(whole[:]), Bucket: 1}
	if err := MoveToRemote(ctx, db, dir, remotes, stored); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "mods/approved.zip")); !os.IsNotExist(err) {
		t.Fatal("still on the disk", err)
	}
	a.Remotes = remotes
	if again := get(sha); again.Code != 200 || !bytes.Equal(again.Body.Bytes(), w.Body.Bytes()) || again.Header().Get("Content-Length") != strconv.Itoa(w.Body.Len()) {
		t.Fatal("the package from R2", again.Code, again.Header())
	}
	object := bucket.objects["/bucket/mods/approved.zip"]
	delete(bucket.objects, "/bucket/mods/approved.zip")
	if w := get(sha); w.Code != 503 || w.Header().Get("Content-Length") != "" {
		t.Fatal("R2 without the archive", w.Code, w.Header())
	}
	bucket.objects["/bucket/mods/approved.zip"] = object
	if err := MoveFromRemote(ctx, db, dir, remotes, stored); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRow(`SELECT COUNT(*) FROM remote_car_layouts`).Scan(&count); err != nil || count != 0 || get(sha).Code != 200 {
		t.Fatal("back on the disk", count, err)
	}
	// Made private: gone for everyone.
	exec(`INSERT INTO mod_editor_state(mod_id,hidden) VALUES(1,1)`)
	if w := get(sha); w.Code != 404 {
		t.Fatal("a private mod's car", w.Code)
	}
}
