package installer

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

// An edited car file keeps its mod managed: it still uninstalls. Hand-changed folders keep their stale record, and
// nothing outside a mod's cars folder can be written.
func TestEditCarFile(t *testing.T) {
	for _, documents := range []bool{false, true} {
		t.Run(fmt.Sprintf("documents=%v", documents), func(t *testing.T) {
			root := t.TempDir()
			mods := filepath.Join(root, "mods")
			os.MkdirAll(filepath.Join(mods, "own", "cars"), 0700)
			os.WriteFile(filepath.Join(mods, "own", "cars", "b.ini"), []byte("old"), 0600)
			os.WriteFile(filepath.Join(root, "outside.ini"), []byte("outside"), 0600)
			local, err := openLocalFS(root)
			if err != nil {
				t.Fatal(err)
			}
			defer local.Close()
			var fsys FileSystem = local
			if documents {
				fsys = documentsFS{local}
			}
			archive, sum := testZIP(t, map[string]string{"car/mod.ini": "[mod]\n", "car/cars/a.ini": "[car]\nlabel = a\n"})
			run := func(opts Options) error {
				opts.ModsDir, opts.FS, opts.TempDir = "mods", fsys, t.TempDir()
				_, err := Run(context.Background(), opts)
				return err
			}
			const key = "gt3r-car"
			if err := run(Options{Command: "install", Key: key, Version: "1", Archive: archive, SHA256: sum}); err != nil {
				t.Fatal(err)
			}
			source := filepath.Join(t.TempDir(), "new.ini")
			os.WriteFile(source, []byte("[car]\nlabel = a\nyear = 1999\n"), 0600)
			edit := func(folder, file string) error {
				return run(Options{Command: "edit", Folder: folder, File: file, Source: source})
			}
			for _, bad := range [][2]string{{"car", "mod.ini"}, {"car", "cars/../mod.ini"}, {"..", "cars/a.ini"}, {"car", "cars/none.ini"},
				{"car/cars", "cars/a.ini"}, {"", "cars/a.ini"}, {"missing", "cars/a.ini"}} {
				if edit(bad[0], bad[1]) == nil {
					t.Errorf("edited %v", bad)
				}
			}
			os.Symlink(filepath.Join(root, "outside.ini"), filepath.Join(mods, "own", "cars", "link.ini"))
			if edit("own", "cars/link.ini") == nil {
				t.Error("edited through a symbolic link")
			}
			for _, good := range [][2]string{{"car", "cars/a.ini"}, {"own", "cars/b.ini"}} {
				if err := edit(good[0], good[1]); err != nil {
					t.Fatal(err)
				}
				if got, _ := os.ReadFile(filepath.Join(mods, good[0], good[1])); string(got) != "[car]\nlabel = a\nyear = 1999\n" {
					t.Errorf("%v holds %q", good, got)
				}
			}
			os.WriteFile(filepath.Join(mods, "car", "mod.ini"), []byte("by hand"), 0600)
			if err := edit("car", "cars/a.ini"); err != nil {
				t.Fatal(err)
			}
			if run(Options{Command: "uninstall", Key: key}) == nil {
				t.Error("a hand-changed mod was uninstalled")
			}
			os.WriteFile(filepath.Join(mods, "car", "mod.ini"), []byte("[mod]\n"), 0600)
			if err := run(Options{Command: "uninstall", Key: key}); err != nil {
				t.Errorf("an edited mod no longer uninstalls: %v", err)
			}
		})
	}
}
