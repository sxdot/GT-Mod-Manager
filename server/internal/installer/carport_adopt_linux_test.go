package installer

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"testing"
)

// A disc car set the app has no record of (the mods folder copied from another device, the state
// directory lost, a folder renamed back) must still keep its cars when more are imported.
func TestDiscCarsAdditiveUnrecorded(t *testing.T) {
	for _, documents := range []bool{false, true} {
		t.Run(fmt.Sprintf("documents=%v", documents), func(t *testing.T) {
			root := t.TempDir()
			os.Mkdir(filepath.Join(root, "mods"), 0700)
			disc := filepath.Join(root, "disc.iso")
			os.WriteFile(disc, []byte("fixture"), 0600)
			local, err := openLocalFS(root)
			if err != nil {
				t.Fatal(err)
			}
			defer local.Close()
			var fsys FileSystem = local
			if documents {
				fsys = documentsFS{local}
			}
			run := func(ctx context.Context, args []string, out io.Writer) error {
				output := args[3]
				os.MkdirAll(filepath.Join(output, "cars"), 0700)
				os.WriteFile(filepath.Join(output, "mod.ini"), []byte("[mod]\n"), 0600)
				for _, label := range args[4:] {
					os.WriteFile(filepath.Join(output, "cars", label+".ini"), []byte(label), 0600)
				}
				return nil
			}
			opts := Options{Command: "install", ModsDir: "mods", FS: fsys, TempDir: t.TempDir(), Key: "gt3r-gt4-disc-cars-scus97328",
				Version: "1", CarPort: CarPortProgram, RunCarPort: run, DiscImage: disc, OtherDisc: disc, DiscCars: true, Cars: []string{"old"}}
			if _, err := Run(context.Background(), opts); err != nil {
				t.Fatal(err)
			}
			states, _ := filepath.Glob(filepath.Join(root, statePrefix+"*"))
			for _, s := range states {
				os.RemoveAll(s)
			}
			opts.Cars = []string{"new"}
			if _, err := Run(context.Background(), opts); err != nil {
				t.Fatal(err)
			}
			set := filepath.Join(root, "mods", DiscCarsFolder(opts.Key), "cars")
			for _, label := range []string{"old", "new"} {
				if _, err := os.Stat(filepath.Join(set, label+".ini")); err != nil {
					t.Errorf("%s: %v", label, err)
				}
			}
		})
	}
}
