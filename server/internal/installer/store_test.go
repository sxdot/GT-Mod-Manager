package installer

import (
	"archive/zip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func testZIP(t *testing.T, files map[string]string) (string, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "test.zip")
	file, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	hash := sha256.New()
	writer := zip.NewWriter(io.MultiWriter(file, hash))
	for name, content := range files {
		entry, err := writer.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := io.WriteString(entry, content); err != nil {
			t.Fatal(err)
		}
	}
	if err := errors.Join(writer.Close(), file.Close()); err != nil {
		t.Fatal(err)
	}
	return path, hex.EncodeToString(hash.Sum(nil))
}

// documentsFS is a real folder used as Android's documents provider is: no real paths and no folder syncs.
type documentsFS struct{ *localFS }

func (documentsFS) Local(string) string       { return "" }
func (documentsFS) SyncDir(name string) error { return nil }

func TestInstallLifecycle(t *testing.T)          { installLifecycle(t, false) }
func TestInstallLifecycleDocuments(t *testing.T) { installLifecycle(t, true) }

func installLifecycle(t *testing.T, documents bool) {
	ctx := context.Background()
	parent := t.TempDir()
	mods := filepath.Join(parent, "mods")
	if err := os.Mkdir(mods, 0700); err != nil {
		t.Fatal(err)
	}
	opts := Options{Command: "list", ModsDir: mods, Key: "gt4r-test-mod"}
	if documents {
		local, err := openLocalFS(parent)
		if err != nil {
			t.Fatal(err)
		}
		defer local.Close()
		opts.FS, opts.ModsDir, opts.TempDir = documentsFS{local}, "mods", t.TempDir()
	}
	if result, err := Run(ctx, opts); err != nil || len(result.Installed) != 0 {
		t.Fatalf("unexpected initial state: %+v, %v", result, err)
	}

	wantFile := func(relative, content string) {
		t.Helper()
		data, err := os.ReadFile(filepath.Join(mods, filepath.FromSlash(relative)))
		if err != nil || string(data) != content {
			t.Fatalf("%s: got %q, %v, want %q", relative, data, err, content)
		}
	}
	wantMissing := func(relative string) {
		t.Helper()
		if _, err := os.Lstat(filepath.Join(mods, filepath.FromSlash(relative))); !errors.Is(err, fs.ErrNotExist) {
			t.Fatalf("%s is still present: %v", relative, err)
		}
	}
	apply := func(wantVersion string) Result {
		t.Helper()
		result, err := Run(ctx, opts)
		if err != nil {
			t.Fatal(err)
		}
		if len(result.Installed) != 1 || result.Installed[0].Current.Version != wantVersion {
			t.Fatalf("unexpected installed version: %+v", result)
		}
		return result
	}

	opts.Command, opts.Version = "install", "1.0"
	opts.Archive, opts.SHA256 = testZIP(t, map[string]string{
		"pack/Car Pack/MOD.INI":                     "[mod]\nname = Cars",
		"pack/Car Pack/files/car":                   "old car",
		"Extra/mod.ini":                             "[mod]\nname = Extra",
		"Extra/textures/wheel-0123456789abcdef.png": "old wheel",
		"README.txt":                                "excluded",
	})
	apply("1.0")
	wantFile("Car_Pack/files/car", "old car")
	wantFile("Car_Pack/mod.ini", "[mod]\nname = Cars")
	wantFile("Extra/textures/wheel-0123456789abcdef.png", "old wheel")
	wantMissing("README.txt")

	// A different installed mod uses the same virtual texture key.
	unmanaged := filepath.Join(mods, "Manual", "textures")
	if err := os.MkdirAll(unmanaged, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(unmanaged, "other-0123456789abcdef.png"), []byte("manual"), 0600); err != nil {
		t.Fatal(err)
	}
	opts.Version = "2.0"
	opts.Archive, opts.SHA256 = testZIP(t, map[string]string{
		"Car Pack/mod.ini":                            "[mod]\nname = Cars 2",
		"Car Pack/files/car":                          "new car",
		"Car Pack/textures/tyre-0123456789abcdef.png": "new wheel",
	})
	conflicted, err := Run(ctx, opts)
	if !errors.Is(err, ErrOverlap) || len(conflicted.Conflicts) != 1 ||
		!strings.Contains(conflicted.Conflicts[0], "textures/0123456789abcdef") {
		t.Fatalf("overlap was not reported: %+v, %v", conflicted, err)
	}
	wantFile("Car_Pack/files/car", "old car")
	opts.AllowOverlaps = true
	result := apply("2.0")
	if result.Installed[0].Previous == nil || result.Installed[0].Previous.Version != "1.0" {
		t.Fatal("previous release was not retained")
	}
	wantFile("Car_Pack/files/car", "new car")
	wantMissing("Extra")

	opts.Command = "rollback"
	apply("1.0")
	wantFile("Car_Pack/files/car", "old car")
	wantFile("Extra/textures/wheel-0123456789abcdef.png", "old wheel")
	opts.Command = "uninstall"
	edited := filepath.Join(mods, "Car_Pack", "files", "car")
	if err := os.WriteFile(edited, []byte("player edit"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := Run(ctx, opts); err == nil || !strings.Contains(err.Error(), "changed outside the app") {
		t.Fatalf("externally edited mod was not protected: %v", err)
	}
	if err := os.WriteFile(edited, []byte("old car"), 0600); err != nil {
		t.Fatal(err)
	}
	if result, err := Run(ctx, opts); err != nil || len(result.Installed) != 0 {
		t.Fatalf("uninstall failed: %+v, %v", result, err)
	}
	wantMissing("Car_Pack")
	wantMissing("Extra")
	wantFile("Manual/textures/other-0123456789abcdef.png", "manual")

	opts.Command, opts.Version = "install", "3"
	opts.Archive, opts.SHA256 = testZIP(t, map[string]string{"manual/mod.ini": "collision"})
	// A folder of the pack already there, put in by hand (letter case aside), is replaced.
	if result, err := Run(ctx, opts); err != nil || len(result.Installed) != 1 {
		t.Fatalf("installing over an unmanaged copy failed: %+v, %v", result, err)
	}
	wantFile("manual/mod.ini", "collision")
	wantMissing("manual/textures")
	wantMissing("Manual")
	opts.Command = "uninstall"
	if _, err := Run(ctx, opts); err != nil {
		t.Fatalf("uninstalling the replacement failed: %v", err)
	}
	wantMissing("manual")
	opts.Command, opts.Version = "install", "4"
	opts.Archive, opts.SHA256 = testZIP(t, map[string]string{"../mod.ini": "unsafe"})
	if _, err := Run(ctx, opts); err == nil {
		t.Fatal("unsafe archive was installed")
	}
	opts.Archive, _ = testZIP(t, map[string]string{"mod.ini": "valid archive, wrong digest"})
	if _, err := Run(ctx, opts); err == nil || !strings.Contains(err.Error(), "SHA-256") {
		t.Fatalf("wrong checksum was not rejected: %v", err)
	}
}

func TestRecoverInterruptedReplacement(t *testing.T) {
	parent := t.TempDir()
	mods := filepath.Join(parent, "mods")
	if err := os.Mkdir(mods, 0700); err != nil {
		t.Fatal(err)
	}
	path, digest := testZIP(t, map[string]string{
		"mod.ini":   "[mod]\nname = Crash test",
		"files/car": "known original",
	})
	opts := Options{Command: "install", ModsDir: mods, Key: "gt3r-crash-test", Version: "1", Archive: path, SHA256: digest}
	if _, err := Run(context.Background(), opts); err != nil {
		t.Fatal(err)
	}
	stateFolders, err := filepath.Glob(filepath.Join(parent, ".gtmodmanager-*"))
	if err != nil || len(stateFolders) != 1 {
		t.Fatalf("state folder: %v %v", stateFolders, err)
	}
	root, err := openLocalFS(parent)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	m := Manager{fs: root, mods: "mods", state: filepath.Base(stateFolders[0])}
	work := filepath.Join(m.state, "txn-42")
	outgoing := filepath.Join(work, "outgoing", "crash-test")
	incoming := filepath.Join(work, "incoming", "crash-test")
	if err := mkdirAll(root, filepath.Dir(outgoing)); err != nil {
		t.Fatal(err)
	}
	if err := mkdirAll(root, incoming); err != nil {
		t.Fatal(err)
	}
	active := filepath.Join("mods", "crash-test")
	j := journal{ID: "txn-42", Started: 2,
		Moves: []relocation{{From: active, To: outgoing}, {From: incoming, To: active}}}
	if err := m.writeJSON("pending.json", j); err != nil {
		t.Fatal(err)
	}
	if err := m.move(active, outgoing); err != nil {
		t.Fatal(err)
	}
	if err := m.move(incoming, active); err != nil {
		t.Fatal(err)
	}
	// Simulate process death after replacing the folders and before committing the ledger.
	opts.Command = "list"
	result, err := Run(context.Background(), opts)
	if err != nil || len(result.Installed) != 1 || result.Installed[0].Current.Version != "1" {
		t.Fatalf("recovery failed: %+v %v", result, err)
	}
	data, err := os.ReadFile(filepath.Join(parent, active, "files", "car"))
	if err != nil || string(data) != "known original" {
		t.Fatalf("original files were not restored: %q %v", data, err)
	}
}

// A state file replacement that stopped after the old file was removed leaves "<name>.new", which is then the valid one.
func TestStateReplacementInterrupted(t *testing.T) {
	parent := t.TempDir()
	if err := os.Mkdir(filepath.Join(parent, "state"), 0700); err != nil {
		t.Fatal(err)
	}
	root, err := openLocalFS(parent)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	m := Manager{fs: documentsFS{root}, mods: "mods", state: "state"}
	if err := m.writeJSON("state.json", ledger{Last: "txn-1", Mods: map[string]Installation{}}); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(filepath.Join(parent, "state", "state.json"), filepath.Join(parent, "state", "state.json.new")); err != nil {
		t.Fatal(err)
	}
	var db ledger
	if err := m.readJSON("state.json", &db); err != nil || db.Last != "txn-1" {
		t.Fatalf("interrupted replacement not read: %+v %v", db, err)
	}
	if err := m.writeJSON("state.json", ledger{Last: "txn-2", Mods: map[string]Installation{}}); err != nil {
		t.Fatal(err)
	}
	if err := m.readJSON("state.json", &db); err != nil || db.Last != "txn-2" {
		t.Fatalf("replacement after recovery: %+v %v", db, err)
	}
	if _, err := os.Lstat(filepath.Join(parent, "state", "state.json.new")); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("pending replacement left behind: %v", err)
	}
}
