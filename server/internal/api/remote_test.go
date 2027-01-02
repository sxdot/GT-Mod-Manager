package api

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"gtmodmanager/server/internal/analytics"
	"gtmodmanager/server/internal/database"
	"gtmodmanager/server/internal/storage"

	_ "modernc.org/sqlite"
)

// fakeR2 is a bucket in memory.
type fakeR2 struct {
	mu      sync.Mutex
	objects map[string][]byte
	spoil   bool          // store something else than was sent
	pause   time.Duration // in the middle of an answer
}

func (f *fakeR2) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.URL.Query().Get("X-Amz-Signature") == "" {
		http.Error(w, "<Code>AccessDenied</Code>", 403)
		return
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	switch r.Method {
	case "PUT":
		data, _ := io.ReadAll(r.Body)
		if f.spoil {
			data[0]++
		}
		f.objects[r.URL.Path] = data
	case "DELETE":
		delete(f.objects, r.URL.Path)
		w.WriteHeader(204)
	case "GET":
		data, ok := f.objects[r.URL.Path]
		if !ok {
			http.Error(w, "<Code>NoSuchKey</Code>", 404)
			return
		}
		if d := r.URL.Query().Get("response-content-disposition"); d != "" {
			w.Header().Set("Content-Disposition", d)
		}
		if f.pause > 0 {
			w.Header().Set("Content-Length", "4")
			w.Write(data[:2])
			w.(http.Flusher).Flush()
			time.Sleep(f.pause)
			w.Write(data[2:4])
			return
		}
		http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(data))
	}
}

func TestArchivesInR2(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	db, err := sql.Open("sqlite", filepath.Join(dir, "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	if _, err := db.Exec(testSchema + analytics.Schema + database.CarPackagesSchema + database.ModFoldersSchema + database.RemoteArchivesSchema + `
		CREATE TABLE IF NOT EXISTS mod_downloads (mod_id INTEGER PRIMARY KEY, downloads INTEGER NOT NULL DEFAULT 0);
		INSERT INTO users(id,username,email,password_hash,role) VALUES(1,'maker','a','x','contributor');
		INSERT INTO mods(id,user_id,name,slug,game,category,status) VALUES
			(1,1,'Track','track','gt4r','tracks','approved'),(2,1,'Race car','car','gt4r','cars','approved'),
			(3,1,'New','new','gt4r','tracks','approved'),(4,1,'Private','private','gt3r','tracks','approved'),
			(5,1,'Quiet','quiet','gt3r','tracks','approved'),(6,1,'Waiting','waiting','gt3r','tracks','pending');
		INSERT INTO car_package_scans VALUES(1);
		INSERT INTO version_folders VALUES(1,'[]'),(2,'[]');
		INSERT INTO mod_editor_state(mod_id,hidden) VALUES(4,1);
		INSERT INTO download_log(ip,kind,version_id,result) VALUES('1.1.1.1','mod',1,'complete'),('1.1.1.2','mod',1,'partial'),
			('1.1.1.1','mod',5,'complete'),('1.1.1.1','mod',5,'complete'),('1.1.1.3','mod',5,'refused')`); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(dir, "mods"), 0700); err != nil {
		t.Fatal(err)
	}
	disk := func(id string) string { return filepath.Join(dir, "mods", "upload-"+id+".zip") }
	for _, id := range []string{"1", "2", "3", "4", "5", "6"} {
		sum := sha256.Sum256([]byte("dat" + id))
		if err := os.WriteFile(disk(id), []byte("dat"+id), 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := db.Exec(`INSERT INTO mod_versions(id,mod_id,version,filename,storage_path,size_bytes,sha256,status)
			VALUES(?,?,'1.0','file-'||?||'.zip','mods/upload-'||?||'.zip',4,?,'approved')`, id, id, id, id, hex.EncodeToString(sum[:])); err != nil {
			t.Fatal(err)
		}
	}
	bucket := &fakeR2{objects: map[string][]byte{}}
	r2 := httptest.NewServer(bucket)
	defer r2.Close()
	remote, err := storage.NewR2(r2.URL, "bucket", "id", "secret")
	if err != nil {
		t.Fatal(err)
	}
	remotes := storage.Buckets{remote}

	// The most popular first, and no archives not looked into, private or waiting mods.
	chosen, used, err := ChooseRemotes(ctx, db, []int64{8})
	if err != nil || used[0] != 0 || len(chosen) != 2 || chosen[0].VersionID != 1 || chosen[0].Addresses != 2 || chosen[1].VersionID != 5 || chosen[1].Addresses != 1 {
		t.Fatalf("chose %+v, %d used: %v", chosen, used, err)
	}
	if one, _, _ := ChooseRemotes(ctx, db, []int64{7}); len(one) != 1 {
		t.Fatalf("7 bytes hold %+v", one)
	}

	// An upload that went wrong leaves the archive where it was.
	bucket.spoil = true
	if err := MoveToRemote(ctx, db, dir, remotes, chosen[0]); err == nil {
		t.Fatal("a spoiled upload was accepted")
	}
	if _, err := os.Stat(disk("1")); err != nil || len(bucket.objects) != 0 {
		t.Fatalf("after a spoiled upload: %v, %d objects", err, len(bucket.objects))
	}
	bucket.spoil = false
	for _, a := range chosen {
		if err := MoveToRemote(ctx, db, dir, remotes, a); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := os.Stat(disk("1")); !os.IsNotExist(err) || string(bucket.objects["/bucket/mods/upload-1.zip"]) != "dat1" {
		t.Fatalf("not moved: %v", err)
	}
	if again, used, _ := ChooseRemotes(ctx, db, []int64{8}); len(again) != 0 || used[0] != 8 {
		t.Fatalf("full, but chose %+v (%d used)", again, used)
	}

	api := &DownloadAPI{Auth: &AuthAPI{DB: db}, DB: db, DataDir: dir, Remotes: remotes}
	mux := http.NewServeMux()
	api.RegisterRoutes(mux)
	site := httptest.NewUnstartedServer(mux)
	site.Config.ReadTimeout = 300 * time.Millisecond
	site.Start()
	defer site.Close()
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	ask := func(method, id, agent, byteRange string) (*http.Response, string) {
		t.Helper()
		req, _ := http.NewRequest(method, site.URL+"/api/v1/versions/"+id+"/download", nil)
		req.Header.Set("User-Agent", agent)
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
		return res, string(body)
	}
	count := func(mod int) (n int) {
		t.Helper()
		if err := db.QueryRow(`SELECT COALESCE(SUM(downloads),0) FROM mod_downloads WHERE mod_id=?`, mod).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	const browser = "Mozilla/5.0 (X11; Linux x86_64; rv:140.0) Gecko/20100101 Firefox/140.0"
	const app = "Mozilla/5.0" // the desktop app, which does not leave the site

	// A browser goes to R2, and counts once.
	for range 2 {
		res, _ := ask("GET", "1", browser, "")
		if res.StatusCode != 302 || !strings.HasPrefix(res.Header.Get("Location"), r2.URL+"/bucket/mods/upload-1.zip?") || res.Header.Get("Cache-Control") != "no-store" {
			t.Fatalf("browser: %d %v", res.StatusCode, res.Header)
		}
		followed, err := http.Get(res.Header.Get("Location"))
		if err != nil {
			t.Fatal(err)
		}
		body, _ := io.ReadAll(followed.Body)
		followed.Body.Close()
		if string(body) != "dat1" || !strings.Contains(followed.Header.Get("Content-Disposition"), "file-1.zip") {
			t.Fatalf("R2 gave %q %v", body, followed.Header)
		}
	}
	if n := count(1); n != 1 {
		t.Fatalf("counted %d", n)
	}
	// What is on the disk comes from there.
	if res, body := ask("GET", "2", browser, ""); res.StatusCode != 200 || body != "dat2" {
		t.Fatalf("disk: %d %q", res.StatusCode, body)
	}
	// The app gets it from the site.
	res, body := ask("GET", "5", app, "")
	if res.StatusCode != 200 || body != "dat5" || res.ContentLength != 4 || !strings.Contains(res.Header.Get("Content-Disposition"), "file-5.zip") {
		t.Fatalf("app: %d %q %v", res.StatusCode, body, res.Header)
	}
	if n := count(5); n != 1 {
		t.Fatalf("counted %d", n)
	}
	if res, body = ask("GET", "5", app, "bytes=2-"); res.StatusCode != 206 || body != "t5" || res.Header.Get("Content-Range") != "bytes 2-3/4" {
		t.Fatalf("range: %d %q %v", res.StatusCode, body, res.Header)
	}
	if res, _ = ask("GET", "5", app, "bytes=9-"); res.StatusCode != 416 {
		t.Fatalf("range past the end: %d", res.StatusCode)
	}
	if res, _ = ask("HEAD", "5", browser, ""); res.StatusCode != 200 || res.ContentLength != 4 {
		t.Fatalf("HEAD: %d %d", res.StatusCode, res.ContentLength)
	}
	// One that takes longer than the server's read timeout still arrives.
	bucket.pause = 900 * time.Millisecond
	if res, body = ask("GET", "5", app, ""); res.StatusCode != 200 || body != "dat5" {
		t.Fatalf("slow: %d %q", res.StatusCode, body)
	}
	bucket.pause = 0

	// An app or a game goes to R2 when it says it can, and GT4 R-Spec's store always. The range is asked for again there.
	for _, who := range [][2]string{{"5", "GT4R mod store"}, {"5?direct=1", app}} {
		id, query, _ := strings.Cut(who[0], "?")
		req, _ := http.NewRequest("GET", site.URL+"/api/v1/versions/"+id+"/download?"+query, nil)
		req.Header.Set("User-Agent", who[1])
		req.Header.Set("Range", "bytes=2-")
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		body, _ := io.ReadAll(res.Body)
		res.Body.Close()
		if !strings.HasPrefix(res.Request.URL.String(), r2.URL) || res.StatusCode != 206 || string(body) != "t5" {
			t.Fatalf("%v: %s gave %d %q", who, res.Request.URL, res.StatusCode, body)
		}
	}

	// A second bucket, in another account, takes what the first has no room for. One that stays keeps its bucket.
	bucket2 := &fakeR2{objects: map[string][]byte{}}
	account2 := httptest.NewServer(bucket2)
	defer account2.Close()
	remote2, err := storage.NewR2(account2.URL, "more", "id2", "secret2")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO car_package_scans VALUES(3)`); err != nil {
		t.Fatal(err)
	}
	if none, _, err := ChooseRemotes(ctx, db, []int64{8, 3}); err != nil || len(none) != 0 {
		t.Fatalf("3 bytes hold %+v: %v", none, err)
	}
	if _, err := db.Exec(`INSERT INTO version_folders VALUES(3,'[]')`); err != nil {
		t.Fatal(err)
	}
	second, used, err := ChooseRemotes(ctx, db, []int64{8, 4})
	if err != nil || len(second) != 1 || second[0].VersionID != 3 || second[0].Bucket != 2 || used[0] != 8 || used[1] != 0 {
		t.Fatalf("for the second bucket: %+v, %v used: %v", second, used, err)
	}
	if err := MoveToRemote(ctx, db, dir, remotes, second[0]); err == nil {
		t.Fatal("moved to a bucket that is not set up")
	}
	if _, err := os.Stat(disk("3")); err != nil {
		t.Fatal(err)
	}
	remotes = append(remotes, remote2)
	api.Remotes = remotes
	if err := MoveToRemote(ctx, db, dir, remotes, second[0]); err != nil {
		t.Fatal(err)
	}
	if string(bucket2.objects["/more/mods/upload-3.zip"]) != "dat3" || len(bucket.objects) != 2 {
		t.Fatalf("second bucket: %v, first: %d objects", bucket2.objects, len(bucket.objects))
	}
	if res, _ := ask("GET", "3", browser, ""); res.StatusCode != 302 || !strings.HasPrefix(res.Header.Get("Location"), account2.URL+"/more/mods/upload-3.zip?") {
		t.Fatalf("browser, second bucket: %d %v", res.StatusCode, res.Header)
	}
	if res, body := ask("GET", "3", app, ""); res.StatusCode != 200 || body != "dat3" {
		t.Fatalf("app, second bucket: %d %q", res.StatusCode, body)
	}
	if out, in, err := BalanceRemotes(ctx, db, []int64{8, 4}); err != nil || len(out) != 0 || len(in) != 0 {
		t.Fatalf("balanced already, but out %+v, in %+v: %v", out, in, err)
	}
	if err := MoveFromRemote(ctx, db, dir, remotes, second[0]); err != nil || len(bucket2.objects) != 0 {
		t.Fatalf("back from the second bucket: %v, %d objects", err, len(bucket2.objects))
	}
	// The site moves new archives by itself: not while another program moves some, one that fails is left alone for an hour.
	mover := &UploadMover{DB: db, DataDir: dir, Remotes: remotes, Limits: []int64{0, 4}}
	lock, err := LockMoves(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := mover.move(ctx); err == nil || len(bucket2.objects) != 0 {
		t.Fatalf("moved beside another program: %v", err)
	}
	lock.Close()
	bucket2.spoil = true
	if err := mover.move(ctx); err != nil || len(mover.failed) != 1 {
		t.Fatalf("a spoiled upload: %v, %v", err, mover.failed)
	}
	bucket2.spoil = false
	if err := mover.move(ctx); err != nil || len(bucket2.objects) != 0 {
		t.Fatalf("tried again at once: %v", err)
	}
	clear(mover.failed)
	if err := mover.move(ctx); err != nil || string(bucket2.objects["/more/mods/upload-3.zip"]) != "dat3" {
		t.Fatalf("not moved by itself: %v, %v", err, bucket2.objects)
	}
	if _, err := os.Stat(disk("3")); !os.IsNotExist(err) {
		t.Fatalf("still on the disk: %v", err)
	}
	if err := MoveFromRemote(ctx, db, dir, remotes, second[0]); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`DELETE FROM car_package_scans WHERE version_id=3`); err != nil {
		t.Fatal(err)
	}

	// Another one became the most popular: the least popular makes room.
	if _, err := db.Exec(`INSERT INTO car_package_scans VALUES(2); INSERT INTO download_log(ip,kind,version_id,result)
		VALUES('1.1.1.1','mod',2,'complete'),('1.1.1.2','mod',2,'complete'),('1.1.1.3','mod',2,'redirected'),('1.1.1.9','mod',1,'redirected'),('1.1.1.8','mod',1,'redirected')`); err != nil {
		t.Fatal(err)
	}
	if out, in, err := BalanceRemotes(ctx, db, []int64{8}); err != nil || len(out) != 1 || out[0].VersionID != 5 || len(in) != 1 || in[0].VersionID != 2 {
		t.Fatalf("balance: out %+v, in %+v: %v", out, in, err)
	}

	// Back to the disk.
	moved, err := database.MovedArchives(ctx, db)
	if err != nil || len(moved) != 2 {
		t.Fatalf("moved %+v: %v", moved, err)
	}
	if err := MoveFromRemote(ctx, db, dir, remotes, moved[1]); err != nil {
		t.Fatal(err)
	}
	if res, body = ask("GET", "5", browser, ""); res.StatusCode != 200 || body != "dat5" || len(bucket.objects) != 1 {
		t.Fatalf("back: %d %q, %d objects", res.StatusCode, body, len(bucket.objects))
	}

	// A deleted version's archive goes from R2 too.
	if err := removeStoredFile(dir, "mods/upload-1.zip"); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`DELETE FROM mod_versions WHERE id=1`); err != nil {
		t.Fatal(err)
	}
	if err := removeDeletedRemotes(ctx, db, remotes); err != nil {
		t.Fatal(err)
	}
	if left, _ := database.RemoteBytes(ctx, db, 1); left != 0 || len(bucket.objects) != 0 {
		t.Fatalf("%d bytes and %d objects left", left, len(bucket.objects))
	}
}

func TestMigrateRemoteArchives(t *testing.T) {
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	if _, err := db.Exec(`CREATE TABLE remote_archives (storage_path TEXT PRIMARY KEY, size_bytes INTEGER NOT NULL, moved_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP);
		INSERT INTO remote_archives(storage_path,size_bytes) VALUES('mods/a.zip',4)`); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := database.MigrateRemoteArchives(context.Background(), db); err != nil {
			t.Fatal(err)
		}
	}
	if bucket, err := database.RemoteBucket(context.Background(), db, "mods/a.zip", 4); err != nil || bucket != 1 {
		t.Fatalf("bucket %d: %v", bucket, err)
	}
}

// inTwoBuckets puts archives of the site's versions into two R2 buckets: mods/upload-1.zip in the first, the others in the
// second. The function it gives clears the buckets as the server does, and checks that only these are left in them.
func inTwoBuckets(t *testing.T, db *sql.DB, keys ...string) func(left ...string) {
	t.Helper()
	ctx := context.Background()
	var remotes storage.Buckets
	var fakes []*fakeR2
	for range 2 {
		fake := &fakeR2{objects: map[string][]byte{}}
		server := httptest.NewServer(fake)
		t.Cleanup(server.Close)
		remote, err := storage.NewR2(server.URL, "bucket", "id", "secret")
		if err != nil {
			t.Fatal(err)
		}
		remotes, fakes = append(remotes, remote), append(fakes, fake)
	}
	if _, err := db.Exec(database.RemoteArchivesSchema); err != nil {
		t.Fatal(err)
	}
	for _, key := range keys {
		bucket := 2
		if key == "mods/upload-1.zip" {
			bucket = 1
		}
		fakes[bucket-1].objects["/bucket/"+key] = []byte("data")
		if _, err := db.Exec(`INSERT INTO remote_archives(storage_path,size_bytes,bucket) VALUES(?,4,?)`, key, bucket); err != nil {
			t.Fatal(err)
		}
	}
	return func(left ...string) {
		t.Helper()
		if err := removeDeletedRemotes(ctx, db, remotes); err != nil {
			t.Fatal(err)
		}
		found := len(fakes[0].objects) + len(fakes[1].objects)
		for _, key := range left {
			if fakes[0].objects["/bucket/"+key] == nil && fakes[1].objects["/bucket/"+key] == nil {
				t.Errorf("%s is gone from R2", key)
			}
		}
		var rows int
		if err := db.QueryRow(`SELECT COUNT(*) FROM remote_archives`).Scan(&rows); err != nil || rows != len(left) || found != len(left) {
			t.Errorf("%d archives in R2 and %d noted, not %d: %v", found, rows, len(left), err)
		}
	}
}
