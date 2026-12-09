package installer

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"testing"
)

// A renamed disc set keeps its cars under the new name and record, the next import from the disc starts a new set, and
// the renamed group is still removed by the app.
func TestRenameDiscSet(t *testing.T) {
	for _, documents := range []bool{false, true} {
		t.Run(fmt.Sprintf("documents=%v", documents), func(t *testing.T) {
			root := t.TempDir()
			os.Mkdir(filepath.Join(root, "mods"), 0700)
			os.Mkdir(filepath.Join(root, "mods", "Taken"), 0700)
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
			const key = "gt3r-gt4-disc-cars-scus97328"
			opts := Options{Command: "install", ModsDir: "mods", FS: fsys, TempDir: t.TempDir(), Key: key, Version: "1",
				CarPort: CarPortProgram, RunCarPort: run, DiscImage: disc, OtherDisc: disc, DiscCars: true, Cars: []string{"subaru"}}
			if _, err := Run(context.Background(), opts); err != nil {
				t.Fatal(err)
			}
			has := func(folder, label string) bool {
				_, err := os.Stat(filepath.Join(root, "mods", folder, "cars", label+".ini"))
				return err == nil
			}
			rename := func(key, name string) (Result, error) {
				return Run(context.Background(), Options{Command: "rename", ModsDir: "mods", FS: fsys, Key: key, Name: name})
			}
			for _, bad := range []string{"has space", "", ".hidden", "gt4_disc_cars_x", "GT3_DISC_CARS", "taken", "gt4_disc_cars_scus97328"} {
				if _, err := rename(key, bad); err == nil {
					t.Errorf("renamed to %q", bad)
				}
			}
			if _, err := rename("gt3r-some-site-mod", "Other"); err == nil {
				t.Error("renamed a mod that is not a disc set")
			}

			result, err := rename(key, "Subaru_from_GT4")
			if err != nil {
				t.Fatal(err)
			}
			const group = "gt3r-gt4-disc-cars-group-subaru-from-gt4"
			if len(result.Installed) != 1 || result.Installed[0].Key != group || result.Installed[0].Current.Folders[0].ID != "Subaru_from_GT4" {
				t.Fatalf("installed after rename: %+v", result.Installed)
			}
			if !has("Subaru_from_GT4", "subaru") {
				t.Fatal("renamed folder lost its car")
			}
			if _, err := os.Stat(filepath.Join(root, "mods", DiscCarsFolder(key))); !os.IsNotExist(err) {
				t.Fatalf("old folder: %v", err)
			}
			states, _ := filepath.Glob(filepath.Join(root, statePrefix+"*", "txn-*"))
			if len(states) != 0 {
				t.Fatalf("transaction left behind: %v", states)
			}

			// The next import starts a new set; the group is untouched.
			opts.Cars = []string{"ford"}
			if _, err := Run(context.Background(), opts); err != nil {
				t.Fatal(err)
			}
			if !has(DiscCarsFolder(key), "ford") || has(DiscCarsFolder(key), "subaru") || !has("Subaru_from_GT4", "subaru") {
				t.Fatal("import after rename mixed the sets")
			}

			// A group can be renamed again; it keeps one record.
			result, err = rename(group, "Subaru")
			if err != nil {
				t.Fatal(err)
			}
			if len(result.Installed) != 2 || !has("Subaru", "subaru") {
				t.Fatalf("second rename: %+v", result.Installed)
			}
			if _, err := Run(context.Background(), Options{Command: "uninstall", ModsDir: "mods", FS: fsys, Key: "gt3r-gt4-disc-cars-group-subaru"}); err != nil {
				t.Fatal(err)
			}
			if _, err := os.Stat(filepath.Join(root, "mods", "Subaru")); !os.IsNotExist(err) {
				t.Fatalf("group not removed: %v", err)
			}
			if !has(DiscCarsFolder(key), "ford") {
				t.Fatal("removing the group touched the disc set")
			}
		})
	}
}
