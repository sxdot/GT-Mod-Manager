package api

import (
	"archive/zip"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"gtmodmanager/server/internal/analytics"
	"gtmodmanager/server/internal/carpackage"
	"gtmodmanager/server/internal/database"
	"gtmodmanager/server/internal/storage"

	"golang.org/x/sys/unix"
)

// Some archives are kept in R2 and not on the server's disk (database.RemoteArchivesSchema). Browsers are sent there, and so
// are the apps and games that say they can go. Others may refuse to leave the site: the server passes the archive through.

// remoteFor gives the bucket an archive has to come from, or nil. The one on the disk goes first.
func (a *DownloadAPI) remoteFor(ctx context.Context, key string, size int64) (*storage.R2, error) {
	if len(a.Remotes) == 0 {
		return nil, nil
	}
	if _, err := os.Lstat(filepath.Join(a.DataDir, "mods", filepath.Base(key))); !errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	bucket, err := database.RemoteBucket(ctx, a.DB, key, size)
	if err != nil || bucket == 0 {
		return nil, err
	}
	return a.Remotes.Bucket(bucket)
}

// followsRedirects says who can be sent to R2: whoever asks for it with ?direct=1, browsers, and GT4 R-Spec's store, which
// could from the start but does not say so. The desktop app up to 1.9 calls itself just "Mozilla/5.0" and stays on the site.
func followsRedirects(r *http.Request) bool {
	return r.URL.Query().Get("direct") == "1" || strings.HasPrefix(r.UserAgent(), "Mozilla/5.0 (") || r.UserAgent() == "GT4R mod store"
}

func (a *DownloadAPI) redirect(w http.ResponseWriter, r *http.Request, remote *storage.R2, id, modID int64, key, disposition string) {
	link, err := remote.VisitorURL(key, disposition)
	if err != nil {
		log.Printf("Link to download %d: %v", id, err)
		fail(w, 503, "Archive unavailable")
		return
	}
	// The server does not see how the download ends. It counts once an hour for each address, and not when it is resumed.
	wanted := r.Header.Get("Range")
	if (wanted == "" || strings.HasPrefix(wanted, "bytes=0-")) && !analytics.ParseUserAgent(r.UserAgent()).Bot {
		ctx := context.WithoutCancel(r.Context())
		var again bool
		err := a.DB.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM download_log WHERE started_at>=? AND ip=? AND version_id=? AND result=?)`,
			time.Now().UTC().Add(-time.Hour).Format(time.DateTime), analytics.ClientIP(r), id, analytics.DownloadRedirected).Scan(&again)
		if err == nil && !again {
			err = database.CountModDownload(ctx, a.DB, modID)
		}
		if err != nil {
			log.Printf("Count download of mod %d: %v", modID, err)
		}
	}
	analytics.LogModDownload(a.DB, r, analytics.ModDownload{Kind: "mod", VersionID: id, Started: time.Now(), Result: analytics.DownloadRedirected})
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	http.Redirect(w, r, link, http.StatusFound)
}

// passThrough answers with an archive from R2. The caller has set the headers that do not depend on it.
func (a *DownloadAPI) passThrough(w http.ResponseWriter, r *http.Request, remote *storage.R2, id int64, key string, size int64) {
	w.Header().Set("Accept-Ranges", "bytes")
	if r.Method == http.MethodHead {
		w.Header().Set("Content-Length", strconv.FormatInt(size, 10))
		return
	}
	// The server's read timeout would otherwise cancel the request, and with it the one to R2, while the archive is sent.
	http.NewResponseController(w).SetReadDeadline(time.Time{})
	res, err := remote.Get(r.Context(), key, r.Header.Get("Range"))
	if err == nil && res.StatusCode == http.StatusOK && res.ContentLength != size {
		res.Body.Close()
		err = fmt.Errorf("%d bytes in R2, not %d", res.ContentLength, size)
	}
	if err != nil {
		if r.Context().Err() == nil {
			log.Printf("Open download %d: %v", id, err)
		}
		w.Header().Del("Content-Disposition")
		w.Header().Del("Accept-Ranges")
		fail(w, 503, "Archive unavailable")
		return
	}
	defer res.Body.Close()
	if value := res.Header.Get("Content-Range"); value != "" {
		w.Header().Set("Content-Range", value)
	}
	if res.StatusCode == http.StatusRequestedRangeNotSatisfiable {
		w.Header().Del("Content-Disposition")
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.WriteHeader(res.StatusCode)
		return
	}
	if res.ContentLength >= 0 {
		w.Header().Set("Content-Length", strconv.FormatInt(res.ContentLength, 10))
	}
	w.WriteHeader(res.StatusCode)
	// (only a Writer: its ReadFrom would go around what counts the bytes)
	if _, err := io.CopyBuffer(struct{ io.Writer }{w}, res.Body, make([]byte, 128*1024)); err != nil && r.Context().Err() == nil {
		log.Printf("Pass on download %d: %v", id, err)
	}
}

// RemoveDeletedRemotes removes the archives of deleted versions from R2, every `every`.
func RemoveDeletedRemotes(ctx context.Context, db *sql.DB, remotes storage.Buckets, every time.Duration) {
	for {
		if err := removeDeletedRemotes(ctx, db, remotes); err != nil && ctx.Err() == nil {
			log.Printf("Remove deleted archives from R2: %v", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(every):
		}
	}
}

func removeDeletedRemotes(ctx context.Context, db *sql.DB, remotes storage.Buckets) error {
	keys, err := database.DeletedRemoteArchives(ctx, db)
	if err != nil {
		return err
	}
	var failed error // (one bucket out of reach does not keep the others from being cleared)
	for key, bucket := range keys {
		remote, err := remotes.Bucket(bucket)
		if err == nil {
			err = remote.Delete(ctx, key)
		}
		if err == nil {
			err = database.RemoveRemoteArchive(ctx, db, key)
		}
		failed = errors.Join(failed, err)
	}
	return failed
}

// ChooseRemotes picks the most popular archives that still fit into the buckets with what is there, up to limits[0] bytes in
// the first bucket, limits[1] in the second and so on. Each goes to the first bucket with room for it.
func ChooseRemotes(ctx context.Context, db *sql.DB, limits []int64) (chosen []database.RemoteArchive, used []int64, err error) {
	left := make([]int64, len(limits))
	for i, limit := range limits {
		bytes, err := database.RemoteBytes(ctx, db, i+1)
		if err != nil {
			return nil, nil, err
		}
		used = append(used, bytes)
		left[i] = limit - bytes
	}
	ranked, err := database.RankedArchives(ctx, db)
	if err != nil {
		return nil, used, err
	}
	for _, a := range ranked {
		if a.Bucket == 0 && place(&a, left) {
			chosen = append(chosen, a)
		}
	}
	return chosen, used, nil
}

// place gives an archive the first bucket with room for it.
func place(a *database.RemoteArchive, left []int64) bool {
	if a.Size <= 0 || a.Size > storage.MaxRemoteObject {
		return false
	}
	for i := range left {
		if a.Size <= left[i] {
			left[i] -= a.Size
			a.Bucket = i + 1
			return true
		}
	}
	return false
}

// BalanceRemotes picks what has to leave R2 and what has to go there so that it holds the most popular archives. One that
// stays keeps its bucket.
func BalanceRemotes(ctx context.Context, db *sql.DB, limits []int64) (out, in []database.RemoteArchive, err error) {
	ranked, err := database.RankedArchives(ctx, db)
	if err != nil {
		return nil, nil, err
	}
	stay := map[string]bool{}
	left := append([]int64(nil), limits...)
	var total int64
	for _, limit := range limits {
		total += limit
	}
	var newcomers []database.RemoteArchive
	for _, a := range ranked {
		if a.Size <= 0 || a.Size > total || a.Size > storage.MaxRemoteObject {
			continue
		}
		if a.Bucket == 0 {
			newcomers = append(newcomers, a)
		} else if a.Bucket <= len(left) && a.Size <= left[a.Bucket-1] {
			left[a.Bucket-1] -= a.Size
			stay[a.Path] = true
		} else {
			continue
		}
		total -= a.Size
	}
	for _, a := range newcomers {
		if place(&a, left) {
			in = append(in, a)
		}
	}
	moved, err := database.MovedArchives(ctx, db)
	for _, a := range moved {
		if !stay[a.Path] {
			out = append(out, a)
		}
	}
	return out, in, err
}

// LockMoves keeps two programs from moving archives at once: the one that came second would take the first one's object for its
// own failed upload and remove it, when it is the only copy left. Close the file to let go.
func LockMoves(dataDir string) (*os.File, error) {
	lock, err := os.OpenFile(filepath.Join(dataDir, ".r2-moves.lock"), os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	if err := unix.Flock(int(lock.Fd()), unix.LOCK_EX|unix.LOCK_NB); err != nil {
		lock.Close()
		return nil, fmt.Errorf("archives are being moved already: %w", err)
	}
	return lock, nil
}

// UploadMover moves archives to R2 by itself, soon after they were approved and looked into.
type UploadMover struct {
	DB      *sql.DB
	DataDir string
	Remotes storage.Buckets
	Limits  []int64 // as ChooseRemotes takes them

	failed map[string]time.Time // archives that could not be moved, and when
}

// Run looks for archives to move every `every`.
func (m *UploadMover) Run(ctx context.Context, every time.Duration) {
	for {
		if err := m.move(ctx); err != nil && ctx.Err() == nil {
			log.Printf("Move archives to R2: %v", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(every):
		}
	}
}

func (m *UploadMover) move(ctx context.Context) error {
	lock, err := LockMoves(m.DataDir)
	if err != nil {
		return err
	}
	defer lock.Close()
	if err := FinishMoves(ctx, m.DB, m.DataDir); err != nil {
		return err
	}
	archives, _, err := ChooseRemotes(ctx, m.DB, m.Limits)
	if err != nil {
		return err
	}
	for _, a := range archives {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if at, ok := m.failed[a.Path]; ok && time.Since(at) < time.Hour {
			continue
		}
		// One that fails stays on the disk, where it is served from, and does not keep the others.
		if err := MoveToRemote(ctx, m.DB, m.DataDir, m.Remotes, a); err != nil {
			if m.failed == nil {
				m.failed = map[string]time.Time{}
			}
			m.failed[a.Path] = time.Now()
			log.Printf("Move %s %s (version %d) to R2: %v", a.Name, a.Version, a.VersionID, err)
			continue
		}
		delete(m.failed, a.Path)
		log.Printf("Moved %s %s (version %d, %d bytes) to R2 bucket %d", a.Name, a.Version, a.VersionID, a.Size, a.Bucket)
	}
	return nil
}

// carLayouts gives where the cars for online races are in an archive, by their packages' names, for all that were found in it.
func carLayouts(ctx context.Context, db *sql.DB, file *os.File, a database.RemoteArchive) (map[string]string, error) {
	names, err := database.CarPackageNames(ctx, db, a.VersionID)
	if err != nil || len(names) == 0 {
		return nil, err
	}
	z, err := zip.NewReader(file, a.Size)
	if err != nil {
		return nil, err
	}
	layouts := map[string]string{}
	for _, p := range carpackage.Find(z) {
		layout, err := p.Layout()
		if err != nil {
			return nil, err
		}
		// Named by what the layout makes, read the way it will be read from R2.
		sum := sha256.New()
		if err := layout.Write(sum, func(offset, size int64) (io.ReadCloser, error) {
			return io.NopCloser(io.NewSectionReader(file, offset, size)), nil
		}); err != nil {
			return nil, err
		}
		text, err := json.Marshal(layout)
		if err != nil {
			return nil, err
		}
		if sha := hex.EncodeToString(sum.Sum(nil)); names[sha] {
			layouts[sha] = string(text)
		}
	}
	if len(layouts) != len(names) {
		return nil, fmt.Errorf("%d of its %d cars found", len(layouts), len(names))
	}
	return layouts, nil
}

// MoveToRemote uploads an archive to its bucket (a.Bucket), reads it back to check it, and only then removes it from the disk. Downloads that are
// running keep the file they opened.
func MoveToRemote(ctx context.Context, db *sql.DB, dataDir string, remotes storage.Buckets, a database.RemoteArchive) error {
	remote, err := remotes.Bucket(a.Bucket)
	if err != nil {
		return err
	}
	file, err := openStoredArchive(dataDir, a.Path, a.Size)
	if err != nil {
		return err
	}
	defer file.Close()
	layouts, err := carLayouts(ctx, db, file, a)
	if err != nil {
		return fmt.Errorf("cars for online races: %w", err)
	}
	for try := 1; ; try++ {
		if _, err = file.Seek(0, io.SeekStart); err != nil {
			return err
		}
		if err = remote.Put(ctx, a.Path, file, a.Size); err == nil {
			err = checkRemote(ctx, remote, a, io.Discard)
		}
		if err == nil {
			break
		}
		if try == 3 || ctx.Err() != nil {
			return errors.Join(err, dropRemote(ctx, remote, a.Path))
		}
		time.Sleep(time.Duration(try) * time.Second)
	}
	added, err := database.AddRemoteArchive(ctx, db, a, layouts)
	if err != nil || !added {
		if err == nil {
			err = errors.New("its version was deleted meanwhile")
		}
		return errors.Join(err, dropRemote(ctx, remote, a.Path))
	}
	return removeStoredFile(dataDir, a.Path)
}

func dropRemote(ctx context.Context, remote *storage.R2, key string) error {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
	defer cancel()
	return remote.Delete(ctx, key)
}

// checkRemote reads an archive from R2 into w and compares it with the checksum it was uploaded under.
func checkRemote(ctx context.Context, remote *storage.R2, a database.RemoteArchive, w io.Writer) error {
	res, err := remote.Get(ctx, a.Path, "")
	if err != nil {
		return err
	}
	defer res.Body.Close()
	sum := sha256.New()
	n, err := io.Copy(io.MultiWriter(w, sum), res.Body)
	if err != nil {
		return fmt.Errorf("read back %s: %w", a.Path, err)
	}
	if n != a.Size || hex.EncodeToString(sum.Sum(nil)) != strings.ToLower(a.SHA256) {
		return fmt.Errorf("%s in R2 differs from the archive", a.Path)
	}
	return nil
}

// FinishMoves removes what a move that was cut short left on the disk: archives already checked and noted as in R2.
func FinishMoves(ctx context.Context, db *sql.DB, dataDir string) error {
	moved, err := database.MovedArchives(ctx, db)
	if err != nil {
		return err
	}
	for _, a := range moved {
		if err := removeStoredFile(dataDir, a.Path); err != nil {
			return err
		}
	}
	return nil
}

// MoveFromRemote brings an archive back to the disk.
func MoveFromRemote(ctx context.Context, db *sql.DB, dataDir string, remotes storage.Buckets, a database.RemoteArchive) error {
	remote, err := remotes.Bucket(a.Bucket)
	if err != nil {
		return err
	}
	final := filepath.Join(dataDir, "mods", filepath.Base(a.Path))
	if _, err := os.Lstat(final); errors.Is(err, os.ErrNotExist) {
		temp, err := os.CreateTemp(filepath.Join(dataDir, "mods"), ".restore-*")
		if err != nil {
			return err
		}
		defer os.Remove(temp.Name())
		defer temp.Close()
		if err := checkRemote(ctx, remote, a, temp); err != nil {
			return err
		}
		if err := errors.Join(temp.Sync(), temp.Close()); err != nil {
			return err
		}
		if err := os.Rename(temp.Name(), final); err != nil {
			return err
		}
		if err := syncFolder(filepath.Dir(final)); err != nil {
			return err
		}
	} else if err != nil {
		return err
	}
	if err := remote.Delete(ctx, a.Path); err != nil {
		return err
	}
	return database.RemoveRemoteArchive(ctx, db, a.Path)
}
