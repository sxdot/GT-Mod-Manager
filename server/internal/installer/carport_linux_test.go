package installer

import (
	"context"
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
