package installer

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestExtractUpdate(t *testing.T) {
	ctx := context.Background()
	path, sum := testZIP(t, map[string]string{"gtmodmanager.exe": "app", "platforms/qwindows.dll": "plugin"})
	dest := filepath.Join(t.TempDir(), "update")
	if err := ExtractUpdate(ctx, path, sum, dest); err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]string{"gtmodmanager.exe": "app", "platforms/qwindows.dll": "plugin"} {
		if data, err := os.ReadFile(filepath.Join(dest, filepath.FromSlash(name))); err != nil || string(data) != want {
			t.Fatalf("%s: %q, %v", name, data, err)
		}
	}
	if err := ExtractUpdate(ctx, path, sum, dest); err == nil {
		t.Fatal("an existing destination was accepted")
	}
	bad := "0" + sum[1:]
	if sum[0] == '0' {
		bad = "1" + sum[1:]
	}
	if err := ExtractUpdate(ctx, path, bad, filepath.Join(t.TempDir(), "x")); err == nil {
		t.Fatal("a wrong checksum was accepted")
	}
	other, otherSum := testZIP(t, map[string]string{"readme.txt": "no app"})
	if err := ExtractUpdate(ctx, other, otherSum, filepath.Join(t.TempDir(), "y")); err == nil {
		t.Fatal("a package without the app was accepted")
	}
	evil, evilSum := testZIP(t, map[string]string{"gtmodmanager.exe": "app", "../escape.dll": "x"})
	if err := ExtractUpdate(ctx, evil, evilSum, filepath.Join(t.TempDir(), "z")); err == nil {
		t.Fatal("a path escaping the destination was accepted")
	}
}
