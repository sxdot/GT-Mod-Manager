package api

import (
	"archive/zip"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"regexp"
	"strconv"
	"time"

	"gtmodmanager/server/internal/analytics"
	"gtmodmanager/server/internal/carpackage"
	"gtmodmanager/server/internal/database"
	"gtmodmanager/server/internal/modfolders"
	"gtmodmanager/server/internal/storage"
)

// CarPackageAPI gives the mod cars of the archives to players in an online race who lack an opponent's car:
// GET /api/v1/car-packages/{sha256}. The game has no TLS of its own and asks over plain HTTP; it checks what it gets against
// the SHA-256 it asked by.
type CarPackageAPI struct {
	DB      *sql.DB
	DataDir string
	Remotes storage.Buckets // hold some of the archives; none without R2
	slots   chan struct{}
}

const maxPackageDownloads = 24 // at once: each reads an archive

var packageName = regexp.MustCompile(`^[0-9a-f]{64}$`)

func (a *CarPackageAPI) RegisterRoutes(mux *http.ServeMux) {
	a.slots = make(chan struct{}, maxPackageDownloads)
	mux.HandleFunc("GET /api/v1/car-packages/{sha256}", a.serve)
}

// Run looks into the archives added since the last look, every `every`.
func (a *CarPackageAPI) Run(ctx context.Context, every time.Duration) {
	for {
		if err := a.Scan(ctx); err != nil && ctx.Err() == nil {
			log.Printf("Car packages: %v", err)
		}
		if err := a.ScanFolders(ctx); err != nil && ctx.Err() == nil {
			log.Printf("Mod folders: %v", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(every):
		}
	}
}

func (a *CarPackageAPI) Scan(ctx context.Context) error {
	archives, err := database.UnscannedArchives(ctx, a.DB)
	if err != nil {
		return err
	}
	for _, archive := range archives {
		if err := ctx.Err(); err != nil {
			return err
		}
		var found []database.CarPackage
		err := a.open(archive, func(r *zip.Reader) error {
			for _, p := range carpackage.Find(r) {
				sha, err := p.SHA256()
				if err != nil {
					return err
				}
				found = append(found, database.CarPackage{SHA256: sha, Label: p.Label, Size: p.Size})
			}
			return nil
		})
		if err != nil { // (looked into again after the next start, not at every turn)
			log.Printf("Car packages of version %d: %v", archive.VersionID, err)
			continue
		}
		if err := database.SaveCarPackages(ctx, a.DB, archive.VersionID, found); err != nil {
			return err
		}
	}
	return nil
}

// ScanFolders notes which folders the archives' mods have, for the game's store. Only the archives' lists of files and small .ini
// files are read.
func (a *CarPackageAPI) ScanFolders(ctx context.Context) error {
	archives, err := database.ArchivesWithoutFolders(ctx, a.DB)
	if err != nil {
		return err
	}
	for _, archive := range archives {
		if err := ctx.Err(); err != nil {
			return err
		}
		folders := []modfolders.Folder{}
		if err := a.open(archive, func(r *zip.Reader) error {
			folders = append(folders, modfolders.Find(r)...)
			return nil
		}); err != nil {
			log.Printf("Mod folders of version %d: %v", archive.VersionID, err)
			continue
		}
		text, err := json.Marshal(folders)
		if err != nil {
			return err
		}
		if err := database.SaveModFolders(ctx, a.DB, archive.VersionID, text); err != nil {
			return err
		}
	}
	return nil
}

func (a *CarPackageAPI) open(archive database.StoredArchive, use func(*zip.Reader) error) error {
	file, err := openStoredArchive(a.DataDir, archive.Path, archive.Size)
	if err != nil {
		return err
	}
	defer file.Close()
	r, err := zip.NewReader(file, archive.Size)
	if err != nil {
		return err
	}
	return use(r)
}

func (a *CarPackageAPI) serve(w http.ResponseWriter, r *http.Request) {
	sha := r.PathValue("sha256")
	if !packageName.MatchString(sha) {
		http.NotFound(w, r)
		return
	}
	archive, label, err := database.FindCarPackage(r.Context(), a.DB, sha)
	if errors.Is(err, sql.ErrNoRows) {
		http.NotFound(w, r)
		return
	}
	if err != nil {
		log.Printf("Car package %s: %v", sha, err)
		fail(w, 500, "Unable to look up the car")
		return
	}
	select {
	case a.slots <- struct{}{}:
		defer func() { <-a.slots }()
	default:
		w.Header().Set("Retry-After", "5")
		fail(w, 503, "Too many downloads at once")
		return
	}
	// Races fetch several cars at once, so these are logged but not limited to one for each address.
	if r.Method == http.MethodGet {
		entry := analytics.ModDownload{Kind: "car", VersionID: archive.VersionID, Label: label, Started: time.Now()}
		counted := &countingWriter{ResponseWriter: w}
		w = counted
		http.NewResponseController(w).SetReadDeadline(time.Time{}) // (it would cancel a request to R2)
		defer func() {
			if counted.status == http.StatusOK {
				entry.Bytes, entry.Result = counted.sent, counted.result()
				analytics.LogModDownload(a.DB, r, entry)
			}
		}()
	}
	err = a.open(archive, func(z *zip.Reader) error {
		for _, p := range carpackage.Find(z) {
			if p.Label != label {
				continue
			}
			// (two cars of one label in one archive: the one asked for)
			if have, err := p.SHA256(); err != nil || have != sha {
				continue
			}
			w.Header().Set("Content-Type", "application/octet-stream")
			w.Header().Set("Content-Length", strconv.FormatInt(p.Size, 10))
			w.Header().Set("X-Content-Type-Options", "nosniff")
			w.Header().Set("Cache-Control", "public, max-age=300")
			http.NewResponseController(w).SetWriteDeadline(time.Now().Add(10 * time.Minute))
			if r.Method == http.MethodHead {
				return nil
			}
			if err := p.Write(w); err != nil {
				log.Printf("Car package %s: %v", sha, err)
				panic(http.ErrAbortHandler) // (what was sent is not whole)
			}
			return nil
		}
		http.NotFound(w, r)
		return nil
	})
	if errors.Is(err, os.ErrNotExist) && len(a.Remotes) > 0 {
		err = a.serveRemote(w, r, archive, sha)
	}
	if err != nil {
		log.Printf("Car package %s: %v", sha, err)
		fail(w, 503, "Archive unavailable")
	}
}

// serveRemote makes the package from the pieces of its archive in R2. The game accepts no redirect.
func (a *CarPackageAPI) serveRemote(w http.ResponseWriter, r *http.Request, archive database.StoredArchive, sha string) error {
	text, bucket, err := database.RemoteCarLayout(r.Context(), a.DB, archive.Path, sha)
	if err != nil {
		return err
	}
	remote, err := a.Remotes.Bucket(bucket)
	if err != nil {
		return err
	}
	var layout carpackage.Layout
	if err := json.Unmarshal([]byte(text), &layout); err != nil {
		return err
	}
	size, err := database.CarPackageSize(r.Context(), a.DB, archive.VersionID, sha)
	if err != nil {
		return err
	}
	header := func() {
		w.Header().Set("Content-Type", "application/octet-stream")
		w.Header().Set("Content-Length", strconv.FormatInt(size, 10))
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Cache-Control", "public, max-age=300")
		http.NewResponseController(w).SetWriteDeadline(time.Now().Add(10 * time.Minute))
	}
	if r.Method == http.MethodHead {
		header()
		return nil
	}
	begun := false
	err = layout.Write(w, func(offset, n int64) (io.ReadCloser, error) {
		res, err := remote.Get(r.Context(), archive.Path, fmt.Sprintf("bytes=%d-%d", offset, offset+n-1))
		if err != nil {
			return nil, err
		}
		if res.StatusCode != http.StatusPartialContent || res.ContentLength != n {
			res.Body.Close()
			return nil, fmt.Errorf("R2 answered %d with %d bytes, not %d", res.StatusCode, res.ContentLength, n)
		}
		if !begun {
			begun = true
			header()
		}
		return res.Body, nil
	})
	if err != nil && begun {
		if r.Context().Err() == nil {
			log.Printf("Car package %s: %v", sha, err)
		}
		panic(http.ErrAbortHandler) // (what was sent is not whole)
	}
	return err
}
