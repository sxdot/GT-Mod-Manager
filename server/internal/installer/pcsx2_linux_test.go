package installer

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestImportPCSX2(t *testing.T) {
	root := t.TempDir()
	mods := filepath.Join(root, "mods")
	dumps := filepath.Join(root, "dumps")
	for _, dir := range []string{mods, dumps} {
		if err := os.Mkdir(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	disc := filepath.Join(root, "game.iso")
	if err := os.WriteFile(disc, []byte("fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dumps, "matched.png"), []byte("fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	tool := filepath.Join(root, "gt4tool")
	const script = `#!/bin/sh
set -eu
test "$1" = pcsx2-pack
test -f "$2"
test -f "$3/replacements/matched.png"
test -f "$3/dumps/matched.png"
test ! -e "$3/host-program"
mkdir "$4/textures"
printf '[mod]\nname = Converted fixture\n' > "$4/mod.ini"
cp "$3/replacements/matched.png" "$4/textures/0123456789abcdef.png"
printf "Converted 1 fixture texture\n"
`
	if err := os.WriteFile(tool, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	file, digest := testZIP(t, map[string]string{
		"textures/SCUS-97436/replacements/matched.png": "replacement fixture",
		"textures/SCUS-97436/host-program":             "ignored",
	})
	opts := Options{Command: "install", ModsDir: mods, Key: "gt4r-conversion", Version: "1",
		Archive: file, SHA256: digest}
	if _, err := Run(context.Background(), opts); err == nil || !strings.Contains(err.Error(), "needs conversion") {
		t.Fatalf("raw pack was not identified: %v", err)
	}
	opts.Converter, opts.DiscImage, opts.TextureDumps = tool, disc, dumps
	result, err := Run(context.Background(), opts)
	if err != nil || len(result.Installed) != 1 {
		t.Fatalf("install conversion failed: %+v %v", result, err)
	}
	data, err := os.ReadFile(filepath.Join(mods, "pcsx2_conversion", "textures", "0123456789abcdef.png"))
	if err != nil || string(data) != "replacement fixture" {
		t.Fatalf("converted texture missing: %q %v", data, err)
	}
}
