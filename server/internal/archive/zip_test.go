package archive

import (
	"archive/zip"
	"os"
	"path/filepath"
	"testing"
)

func makeZIP(t *testing.T, names []string) string {
	t.Helper()

	filename := filepath.Join(t.TempDir(), "test.zip")

	file, err := os.Create(filename)
	if err != nil {
		t.Fatal(err)
	}

	writer := zip.NewWriter(file)

	for _, name := range names {
		entry, err := writer.Create(name)
		if err != nil {
			t.Fatal(err)
		}

		if _, err := entry.Write([]byte("test mod data")); err != nil {
			t.Fatal(err)
		}
	}

	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}

	if err := file.Close(); err != nil {
		t.Fatal(err)
	}

	return filename
}

func TestValidZIP(t *testing.T) {
	filename := makeZIP(t, []string{
		"textures/car.png",
		"README.txt",
	})

	info, err := ValidateZIP(filename)
	if err != nil {
		t.Fatal(err)
	}

	if info.Files != 2 {
		t.Fatalf("expected 2 files, got %d", info.Files)
	}
}

func TestUnsafePaths(t *testing.T) {
	cases := []string{
		"../outside.txt",
		"textures/../../outside.txt",
		"/absolute.txt",
		"C:/Windows/file.txt",
		"textures\\file.txt",
		"textures/CON.txt",
		"textures/NUL",
		"textures/file.txt ",
	}

	for _, name := range cases {
		t.Run(name, func(t *testing.T) {
			filename := makeZIP(t, []string{name})

			if _, err := ValidateZIP(filename); err == nil {
				t.Fatal("unsafe path accepted")
			}
		})
	}
}

func TestDuplicatePaths(t *testing.T) {
	filename := makeZIP(t, []string{
		"textures/car.png",
		"textures/CAR.png",
	})

	if _, err := ValidateZIP(filename); err == nil {
		t.Fatal("duplicate path accepted")
	}
}

func TestEmptyZIP(t *testing.T) {
	filename := makeZIP(t, nil)

	if _, err := ValidateZIP(filename); err == nil {
		t.Fatal("empty archive accepted")
	}
}

func TestInvalidZIP(t *testing.T) {
	filename := filepath.Join(t.TempDir(), "invalid.zip")

	if err := os.WriteFile(
		filename, []byte("not a zip"), 0600,
	); err != nil {
		t.Fatal(err)
	}

	if _, err := ValidateZIP(filename); err == nil {
		t.Fatal("invalid archive accepted")
	}
}
