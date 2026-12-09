package archive

import (
	"archive/zip"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// makeHeaderZIP writes entries the way some Windows tools do: names ending in
// a separator are folder entries with no data.
func makeHeaderZIP(t *testing.T, names []string) string {
	t.Helper()
	filename := filepath.Join(t.TempDir(), "test.zip")
	file, err := os.Create(filename)
	if err != nil {
		t.Fatal(err)
	}
	writer := zip.NewWriter(file)
	for _, name := range names {
		entry, err := writer.CreateHeader(&zip.FileHeader{Name: name, Method: zip.Deflate})
		if err != nil {
			t.Fatal(err)
		}
		if !strings.HasSuffix(name, "/") && !strings.HasSuffix(name, "\\") {
			if _, err := entry.Write([]byte(strings.Repeat("mod data ", 100))); err != nil {
				t.Fatal(err)
			}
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

func entryNames(t *testing.T, filename string) []string {
	t.Helper()
	reader, err := zip.OpenReader(filename)
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	var names []string
	for _, f := range reader.File {
		names = append(names, f.Name)
	}
	return names
}

// The layout of bmw_m6_gt3.zip, which was rejected on 2026-12-09 as
// "unsafe archive path", written with Compress-Archive style separators.
var m6Layout = []string{
	`cars\`, `images\`, `models\`, `wheels\`,
	`cars\bmw_m6_gt3_18.ini`,
	`images\bmw_m6_gt3_18.png`,
	`images\bmw_m6_gt3_18_thumb.png`,
	`mod.ini`,
	`models\bmw_m6_gt3.glb`,
	`models\bmw_m6_gt3_rim.glb`,
	`README.txt`,
	`wheels\bmw_m6_gt3_rim.ini`,
}

func TestBackslashZIPRejectedWithReason(t *testing.T) {
	filename := makeHeaderZIP(t, m6Layout)
	_, err := VerifyZIP(context.Background(), filename)
	rejection, ok := AsRejection(err)
	if !ok {
		t.Fatalf("expected a rejection, got %v", err)
	}
	if rejection.Error() != `"cars\": uses "\" as a folder separator; folders in a ZIP must be separated by "/"` {
		t.Fatalf("unhelpful rejection: %v", rejection)
	}
}

func TestNormalizeBackslashZIP(t *testing.T) {
	filename := makeHeaderZIP(t, m6Layout)
	changed, err := NormalizeZIP(context.Background(), filename)
	if err != nil || !changed {
		t.Fatalf("normalize: changed=%t err=%v", changed, err)
	}
	info, err := VerifyZIP(context.Background(), filename)
	if err != nil {
		t.Fatal("normalized archive rejected:", err)
	}
	if info.Files != 8 {
		t.Fatalf("expected 8 files, got %d", info.Files)
	}
	names := entryNames(t, filename)
	for i, name := range names {
		if want := strings.ReplaceAll(m6Layout[i], `\`, "/"); name != want {
			t.Fatalf("entry %d is %q, want %q", i, name, want)
		}
	}
	reader, err := zip.OpenReader(filename)
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	for _, f := range reader.File {
		if strings.HasSuffix(f.Name, "/") != f.FileInfo().IsDir() {
			t.Fatalf("%s: folder flag does not match its name", f.Name)
		}
	}
}

func TestNormalizeDotSlashPrefix(t *testing.T) {
	filename := makeHeaderZIP(t, []string{"./mod.ini", "./cars/car.ini"})
	if changed, err := NormalizeZIP(context.Background(), filename); err != nil || !changed {
		t.Fatalf("normalize: changed=%t err=%v", changed, err)
	}
	if _, err := VerifyZIP(context.Background(), filename); err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(entryNames(t, filename), ","); got != "mod.ini,cars/car.ini" {
		t.Fatalf("names %s", got)
	}
}

func TestNormalizeLeavesStandardZIPAlone(t *testing.T) {
	filename := makeHeaderZIP(t, []string{"cars/", "cars/car.ini", "mod.ini"})
	before, _ := os.ReadFile(filename)
	if changed, err := NormalizeZIP(context.Background(), filename); err != nil || changed {
		t.Fatalf("normalize: changed=%t err=%v", changed, err)
	}
	after, _ := os.ReadFile(filename)
	if string(before) != string(after) {
		t.Fatal("standard archive was rewritten")
	}
}

// Normalizing separators must never turn an unsafe name into a safe one.
func TestNormalizedUnsafePathsStillRejected(t *testing.T) {
	for name, reason := range map[string]string{
		`..\outside.txt`:          `".." path component`,
		`mod\..\..\outside.txt`:   `".." path component`,
		`\absolute.txt`:           "absolute path",
		`C:\Windows\evil.dll`:     `contains ":"`,
		`\\server\share\file.txt`: "absolute path",
		`./../outside.txt`:        `".." path component`,
		`mod\\file.txt`:           "empty folder name",
		`mod\CON.txt`:             "reserved Windows device name",
		`mod\file.txt `:           "ends with a dot or space",
	} {
		t.Run(name, func(t *testing.T) {
			filename := makeHeaderZIP(t, []string{name})
			if _, err := NormalizeZIP(context.Background(), filename); err != nil {
				t.Fatal(err)
			}
			_, err := VerifyZIP(context.Background(), filename)
			if err == nil {
				t.Fatal("unsafe path accepted after normalization")
			}
			if !strings.Contains(err.Error(), reason) {
				t.Fatalf("expected %q in %v", reason, err)
			}
		})
	}
}

func TestRejectionMessages(t *testing.T) {
	for name, reason := range map[string]string{
		"mod/a|b.txt":     "characters < > | ? * \"",
		"mod/./file.txt":  `"." path component`,
		"mod/file.":       "ends with a dot or space",
		"mod/NUL":         "reserved Windows device name",
		"/etc/passwd":     "absolute path",
		"mod/a:b.txt":     `contains ":"`,
		"mod/ctrl\x01.ok": "control character",
	} {
		t.Run(name, func(t *testing.T) {
			_, err := VerifyZIP(context.Background(), makeZIP(t, []string{name}))
			rejection, ok := AsRejection(err)
			if !ok || !strings.Contains(rejection.Error(), reason) || rejection.Entry != name {
				t.Fatalf("expected %q for %q, got %v", reason, name, err)
			}
		})
	}
}

func TestStructuralErrorsAreRejections(t *testing.T) {
	filename := filepath.Join(t.TempDir(), "truncated.zip")
	if err := os.WriteFile(filename, []byte(strings.Repeat("x", 100)), 0600); err != nil {
		t.Fatal(err)
	}
	if _, ok := AsRejection(func() error { _, err := VerifyZIP(context.Background(), filename); return err }()); !ok {
		t.Fatal("truncated archive not reported as a rejection")
	}
}
