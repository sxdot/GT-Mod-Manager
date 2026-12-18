package installer

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPortCars(t *testing.T) {
	root := t.TempDir()
	mods := filepath.Join(root, "mods")
	if err := os.Mkdir(mods, 0700); err != nil {
		t.Fatal(err)
	}
	disc := filepath.Join(root, "gt3.iso")
	if err := os.WriteFile(disc, []byte("fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	tool := filepath.Join(root, "gtcarport")
	const script = `#!/bin/sh
set -eu
test -f "$1"
test -f "$2/mod.ini"
test -f "$2/cars/fixture_car.ini"
mkdir -p "$3/cars"
printf '[mod]\nname = Fixture (GT3)\n' > "$3/mod.ini"
printf '[car]\nlabel = fixture_car\ndonor = gt3_donor\n' > "$3/cars/fixture_car.ini"
printf "1 cars converted\n"
`
	if err := os.WriteFile(tool, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	file, digest := testZIP(t, map[string]string{
		"fixture-cars/mod.ini":                "[mod]\nname = Fixture\n",
		"fixture-cars/cars/fixture_car.ini":   "[car]\nlabel = fixture_car\n",
		"fixture-cars/files/car/lod/model000": "body",
	})
	opts := Options{Command: "install", ModsDir: mods, Key: "gt4r-fixture", Version: "1", Archive: file, SHA256: digest,
		CarPort: tool, DiscImage: disc}
	if _, err := Run(context.Background(), opts); err == nil || !strings.Contains(err.Error(), "GT3 Revisited only") {
		t.Fatalf("a GT4 Revisited key was accepted: %v", err)
	}
	opts.Key = "gt3r-fixture"
	result, err := Run(context.Background(), opts)
	if err != nil || len(result.Installed) != 1 || result.Installed[0].Key != "gt3r-fixture" {
		t.Fatalf("car conversion install failed: %+v %v", result, err)
	}
	data, err := os.ReadFile(filepath.Join(mods, "fixture-cars", "cars", "fixture_car.ini"))
	if err != nil || !strings.Contains(string(data), "gt3_donor") {
		t.Fatalf("converted car missing: %q %v", data, err)
	}
	if _, err := os.Stat(filepath.Join(mods, "fixture-cars", "files")); err == nil {
		t.Fatal("the GT4 Revisited files were installed beside the conversion")
	}
	if _, err := os.Stat(filepath.Join(mods, "fixture-cars", "car-conversion-log.txt")); err != nil {
		t.Fatalf("conversion report missing: %v", err)
	}
	// Reinstalling the same version replaces the conversion, with no rollback copy of it.
	result, err = Run(context.Background(), opts)
	if err != nil || len(result.Installed) != 1 || result.Installed[0].Current.Version != "1" || result.Installed[0].Previous != nil {
		t.Fatalf("reinstalling the conversion failed: %+v %v", result, err)
	}
	if _, err := os.Stat(filepath.Join(mods, "fixture-cars", "cars", "fixture_car.ini")); err != nil {
		t.Fatalf("reinstalled conversion missing: %v", err)
	}
	opts.CarPort = ""
	if _, err := Run(context.Background(), opts); err == nil || !strings.Contains(err.Error(), "already installed") {
		t.Fatalf("a plain install of the installed version was accepted: %v", err)
	}
}

func TestRemovedElsewhere(t *testing.T) {
	root := t.TempDir()
	mods := filepath.Join(root, "mods")
	if err := os.Mkdir(mods, 0700); err != nil {
		t.Fatal(err)
	}
	file, digest := testZIP(t, map[string]string{"gone/mod.ini": "[mod]\nname = Gone\n"})
	opts := Options{Command: "install", ModsDir: mods, Key: "gt3r-gone", Version: "1", Archive: file, SHA256: digest}
	if _, err := Run(context.Background(), opts); err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(filepath.Join(mods, "gone")); err != nil {
		t.Fatal(err)
	}
	result, err := Run(context.Background(), opts)
	if err != nil || len(result.Installed) != 1 {
		t.Fatalf("reinstall after removal elsewhere failed: %+v %v", result, err)
	}
	if _, err := os.Stat(filepath.Join(mods, "gone", "mod.ini")); err != nil {
		t.Fatalf("reinstalled folder missing: %v", err)
	}
	if err := os.RemoveAll(filepath.Join(mods, "gone")); err != nil {
		t.Fatal(err)
	}
	result, err = Run(context.Background(), Options{Command: "uninstall", ModsDir: mods, Key: "gt3r-gone"})
	if err != nil || len(result.Installed) != 0 {
		t.Fatalf("uninstall after removal elsewhere failed: %+v %v", result, err)
	}
}

func TestDiscCars(t *testing.T) {
	root := t.TempDir()
	mods := filepath.Join(root, "mods")
	if err := os.Mkdir(mods, 0700); err != nil {
		t.Fatal(err)
	}
	gt3, gt4 := filepath.Join(root, "gt3.iso"), filepath.Join(root, "gt4.iso")
	for _, disc := range []string{gt3, gt4} {
		if err := os.WriteFile(disc, []byte("fixture"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	tool := filepath.Join(root, "gtcarport")
	const script = `#!/bin/sh
set -eu
test "$1" = gt3-to-gt4
test -f "$2"
test -f "$3"
out="$4"
shift 4
mkdir -p "$out/cars"
printf '[mod]\nname = Gran Turismo 3 cars\n' > "$out/mod.ini"
for label; do printf '[car]\nlabel = %s_gt3\n' "$label" > "$out/cars/${label}_gt3.ini"; done
printf "%d cars converted, 0 not\n" $#
`
	if err := os.WriteFile(tool, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	opts := Options{Command: "install", ModsDir: mods, Key: "gt4r-gt3-disc-cars", Version: "1", CarPort: tool,
		DiscImage: gt4, OtherDisc: gt3, DiscCars: true, Cars: []string{"r34_gtr_v_99", "impreza_wrx_00_ext", "r34_gtr_v_99"}}
	result, err := Run(context.Background(), opts)
	if err != nil || len(result.Installed) != 1 || result.Installed[0].Current.Folders[0].ID != "gt3_disc_cars" {
		t.Fatalf("disc cars install failed: %+v %v", result, err)
	}
	for _, car := range []string{"r34_gtr_v_99_gt3", "impreza_wrx_00_ext_gt3"} {
		if _, err := os.Stat(filepath.Join(mods, "gt3_disc_cars", "cars", car+".ini")); err != nil {
			t.Fatalf("%s missing: %v", car, err)
		}
	}
	if data, err := os.ReadFile(filepath.Join(mods, "gt3_disc_cars", "car-conversion-log.txt")); err != nil || !strings.Contains(string(data), "2 cars converted") {
		t.Fatalf("conversion report: %q %v", data, err)
	}
	// Reselecting one car reinstalls it without removing the other.
	opts.Cars = []string{"r34_gtr_v_99"}
	if _, err := Run(context.Background(), opts); err != nil {
		t.Fatalf("reconverting failed: %v", err)
	}
	if _, err := os.Stat(filepath.Join(mods, "gt3_disc_cars", "cars", "impreza_wrx_00_ext_gt3.ini")); err != nil {
		t.Fatal("an unselected installed car was removed")
	}
	opts.Cars = []string{"../escape"}
	if _, err := Run(context.Background(), opts); err == nil || !strings.Contains(err.Error(), "invalid car label") {
		t.Fatalf("a bad label was accepted: %v", err)
	}
	opts.Cars, opts.OtherDisc = []string{"all"}, filepath.Join(root, "missing.iso")
	if _, err := Run(context.Background(), opts); err == nil || !strings.Contains(err.Error(), "Gran Turismo 3 disc image is unavailable") {
		t.Fatalf("a missing disc was accepted: %v", err)
	}
	if _, err := Run(context.Background(), Options{Command: "install", ModsDir: mods, Key: "gt4r-gt3-disc-cars", Version: "1", DiscCars: true}); err == nil {
		t.Fatal("disc cars without a converter or cars were accepted")
	}
}

// TestDiscCourses: a disc-courses key converts the GT4 disc's courses, for GT3 Revisited only.
func TestDiscCourses(t *testing.T) {
	root := t.TempDir()
	mods := filepath.Join(root, "mods")
	if err := os.Mkdir(mods, 0700); err != nil {
		t.Fatal(err)
	}
	gt3, gt4 := filepath.Join(root, "gt3.iso"), filepath.Join(root, "gt4.iso")
	for _, disc := range []string{gt3, gt4} {
		if err := os.WriteFile(disc, []byte("fixture"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	run := func(ctx context.Context, args []string, out io.Writer) error {
		if args[0] != "gt4-courses" || args[1] != gt4 || args[2] != gt3 {
			return fmt.Errorf("unexpected arguments %q", args)
		}
		if err := os.MkdirAll(filepath.Join(args[3], "courses"), 0700); err != nil {
			return err
		}
		for _, label := range args[4:] {
			os.WriteFile(filepath.Join(args[3], "courses", "gt4_"+label+".ini"), []byte("[course]\n"), 0600)
		}
		return os.WriteFile(filepath.Join(args[3], "mod.ini"), []byte("[mod]\n"), 0600)
	}
	opts := Options{Command: "install", ModsDir: mods, Key: "gt3r-gt4-disc-courses-scus97328", Version: "1", CarPort: CarPortProgram,
		RunCarPort: run, DiscImage: gt3, OtherDisc: gt4, DiscCars: true, Cars: []string{"r_tsukuba", "nurburgring"}}
	if _, err := Run(context.Background(), opts); err != nil {
		t.Fatal(err)
	}
	for _, label := range opts.Cars {
		if _, err := os.Stat(filepath.Join(mods, "gt4_disc_courses_scus97328", "courses", "gt4_"+label+".ini")); err != nil {
			t.Fatal(err)
		}
	}
	opts.Key = "gt4r-gt4-disc-courses-scus97328"
	if _, err := Run(context.Background(), opts); err == nil || !strings.Contains(err.Error(), "GT3 Revisited only") {
		t.Fatalf("courses for GT4 Revisited were accepted: %v", err)
	}
}

// TestDiscCarsDocuments converts with an in-process converter into a folder with no real path (Android).
func TestDiscCarsDocuments(t *testing.T) {
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, "mods"), 0700); err != nil {
		t.Fatal(err)
	}
	gt3, gt4 := filepath.Join(root, "gt3.iso"), filepath.Join(root, "gt4.iso")
	for _, disc := range []string{gt3, gt4} {
		if err := os.WriteFile(disc, []byte("fixture"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	local, err := openLocalFS(root)
	if err != nil {
		t.Fatal(err)
	}
	defer local.Close()
	run := func(ctx context.Context, args []string, out io.Writer) error {
		if args[0] != "gt3-to-gt4" || args[1] != gt3 || args[2] != gt4 {
			return fmt.Errorf("unexpected arguments %q", args)
		}
		if err := os.MkdirAll(filepath.Join(args[3], "cars"), 0700); err != nil {
			return err
		}
		os.WriteFile(filepath.Join(args[3], "mod.ini"), []byte("[mod]\n"), 0600)
		for _, label := range args[4:] {
			os.WriteFile(filepath.Join(args[3], "cars", label+"_gt3.ini"), []byte(label), 0600)
		}
		fmt.Fprintf(out, "%d cars converted\n", len(args)-4)
		return nil
	}
	opts := Options{Command: "install", ModsDir: "mods", FS: documentsFS{local}, TempDir: t.TempDir(),
		Key: "gt4r-gt3-disc-cars", Version: "1", CarPort: CarPortProgram, RunCarPort: run,
		DiscImage: gt4, OtherDisc: gt3, DiscCars: true, Cars: []string{"r34_gtr_v_99"}}
	if result, err := Run(context.Background(), opts); err != nil || len(result.Installed) != 1 {
		t.Fatalf("disc cars install failed: %+v %v", result, err)
	}
	if data, err := os.ReadFile(filepath.Join(root, "mods", "gt3_disc_cars", "cars", "r34_gtr_v_99_gt3.ini")); err != nil || string(data) != "r34_gtr_v_99" {
		t.Fatalf("converted car: %q %v", data, err)
	}
	if _, err := os.Stat(filepath.Join(root, "mods", "gt3_disc_cars", "car-conversion-log.txt")); err != nil {
		t.Fatal(err)
	}
	opts.Command = "uninstall"
	if _, err := Run(context.Background(), opts); err != nil {
		t.Fatal(err)
	}
}

// Exercise both directions and Android's provider semantics, including partial/empty results.
func TestDiscCarsAdditive(t *testing.T) {
	for _, documents := range []bool{false, true} {
		for _, game := range []string{"gt3r", "gt4r"} {
			t.Run(fmt.Sprintf("%s/documents=%v", game, documents), func(t *testing.T) {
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
				generation := "first"
				var selected []string
				run := func(ctx context.Context, args []string, out io.Writer) error {
					selected = append([]string(nil), args[4:]...)
					output := args[3]
					if err := os.MkdirAll(filepath.Join(output, "cars"), 0700); err != nil {
						return err
					}
					os.WriteFile(filepath.Join(output, "mod.ini"), []byte("[mod]\n"), 0600)
					for _, label := range selected {
						if label == "broken" {
							continue
						}
						for _, name := range []string{"cars/" + label + ".ini", "files/" + label + "/model.bin", "images/" + label + ".png"} {
							path := filepath.Join(output, name)
							if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
								return err
							}
							if err := os.WriteFile(path, []byte(generation), 0600); err != nil {
								return err
							}
						}
					}
					return nil
				}
				source := "gt4"
				if game == "gt4r" {
					source = "gt3"
				}
				opts := Options{Command: "install", ModsDir: "mods", FS: fsys, TempDir: t.TempDir(), Key: game + "-" + source + "-disc-cars-scus97328", Version: "1", CarPort: CarPortProgram, RunCarPort: run, DiscImage: disc, OtherDisc: disc, DiscCars: true, Cars: []string{"old"}}
				check := func(label, want string) {
					t.Helper()
					for _, name := range []string{"cars/" + label + ".ini", "files/" + label + "/model.bin", "images/" + label + ".png"} {
						data, err := os.ReadFile(filepath.Join(root, "mods", DiscCarsFolder(opts.Key), name))
						if err != nil || string(data) != want {
							t.Fatalf("%s: %q, %v; want %s", name, data, err, want)
						}
					}
				}
				if _, err := Run(context.Background(), opts); err != nil {
					t.Fatal(err)
				}
				generation = "second"
				opts.Cars = []string{"new", "broken"}
				if _, err := Run(context.Background(), opts); err != nil {
					t.Fatal(err)
				}
				if strings.Join(selected, ",") != "new,broken" {
					t.Fatalf("reconverted unselected cars: %v", selected)
				}
				check("old", "first")
				check("new", "second")
				generation = "repair"
				opts.Cars = []string{"old"}
				if _, err := Run(context.Background(), opts); err != nil {
					t.Fatal(err)
				}
				check("old", "repair")
				check("new", "second")
				opts.Cars = []string{"broken"}
				if _, err := Run(context.Background(), opts); err == nil {
					t.Fatal("empty conversion accepted")
				}
				check("old", "repair")
				check("new", "second")
				opts.Command = "uninstall"
				if _, err := Run(context.Background(), opts); err != nil {
					t.Fatal(err)
				}
				if _, err := os.Stat(filepath.Join(root, "mods", DiscCarsFolder(opts.Key))); !os.IsNotExist(err) {
					t.Fatalf("uninstall: %v", err)
				}
			})
		}
	}
}

func TestSpecIIDiscCarsFolder(t *testing.T) {
	for key, want := range map[string]string{
		"specii-gt3-disc-cars-scus97102": "specii_gt3_disc_cars_scus97102",
		"specii-gt3-disc-cars":           "specii_gt3_disc_cars",
		"gt4r-gt3-disc-cars-scus97102":   "gt3_disc_cars_scus97102",
	} {
		if got := DiscCarsFolder(key); got != want {
			t.Errorf("DiscCarsFolder(%q) = %q, want %q", key, got, want)
		}
	}
	if _, err := Run(context.Background(), Options{Command: "install", Key: "specii-some-mod", Version: "1.0.0"}); err == nil {
		t.Error("a SpecII key installed an archive")
	}
}

func TestRemoveCars(t *testing.T) {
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
			files := func(stem string) []string {
				return []string{"cars/" + stem + ".ini", "files/" + stem + "/model.bin", "images/" + stem + ".png",
					"images/" + stem + "_thumb.png", "models/g3_" + stem + "_menu.glb"}
			}
			run := func(ctx context.Context, args []string, out io.Writer) error {
				output := args[3]
				os.MkdirAll(output, 0700)
				os.WriteFile(filepath.Join(output, "mod.ini"), []byte("[mod]\n"), 0600)
				for _, label := range args[4:] {
					for _, name := range files(label + "_gt3") {
						path := filepath.Join(output, name)
						os.MkdirAll(filepath.Dir(path), 0700)
						os.WriteFile(path, []byte(label), 0600)
					}
				}
				return nil
			}
			opts := Options{Command: "install", ModsDir: "mods", FS: fsys, TempDir: t.TempDir(), Key: "gt4r-gt3-disc-cars-scus97102", Version: "1", CarPort: CarPortProgram, RunCarPort: run, DiscImage: disc, OtherDisc: disc, DiscCars: true, Cars: []string{"mini", "mini_cooper", "nsx"}}
			if _, err := Run(context.Background(), opts); err != nil {
				t.Fatal(err)
			}
			set := filepath.Join(root, "mods", DiscCarsFolder(opts.Key))
			present := func(stem string) bool {
				t.Helper()
				n := 0
				for _, name := range files(stem) {
					if _, err := os.Stat(filepath.Join(set, name)); err == nil {
						n++
					}
				}
				if n != 0 && n != len(files(stem)) {
					t.Fatalf("%s: %d of its files", stem, n)
				}
				return n != 0
			}
			opts = Options{Command: "remove-cars", ModsDir: "mods", FS: fsys, TempDir: opts.TempDir, Key: opts.Key, Cars: []string{"mini_gt3", "nsx_gt3"}}
			if _, err := Run(context.Background(), opts); err != nil {
				t.Fatal(err)
			}
			if present("mini_gt3") || present("nsx_gt3") || !present("mini_cooper_gt3") {
				t.Fatal("removed the wrong cars")
			}
			if _, err := os.Stat(filepath.Join(set, "mod.ini")); err != nil {
				t.Fatal("removed mod.ini")
			}
			opts.Cars = []string{"nsx_gt3"}
			if _, err := Run(context.Background(), opts); err == nil {
				t.Fatal("removed a car that is not there")
			}
			opts.Command = "rollback"
			if _, err := Run(context.Background(), opts); err != nil {
				t.Fatal(err)
			}
			if !present("mini_gt3") || !present("nsx_gt3") {
				t.Fatal("rollback did not bring the cars back")
			}
		})
	}
}
