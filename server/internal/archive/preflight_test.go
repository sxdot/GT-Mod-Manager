package archive

import (
	"archive/zip"
	"context"
	"encoding/binary"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"testing"
)

func TestPreflightValidZIP(t *testing.T) {
	filename := makeZIP(t, []string{
		"textures/car.png",
		"README.txt",
	})

	if err := PreflightZIP(filename); err != nil {
		t.Fatal(err)
	}
}

func TestPreflightOversizedDirectory(t *testing.T) {
	filename := makeZIP(t, []string{"test.txt"})

	data, err := os.ReadFile(filename)
	if err != nil {
		t.Fatal(err)
	}

	offset := len(data) - 22

	binary.LittleEndian.PutUint32(
		data[offset+12:],
		uint32(MaxCentralDirectoryBytes+1),
	)

	if err := os.WriteFile(filename, data, 0600); err != nil {
		t.Fatal(err)
	}

	if err := PreflightZIP(filename); err == nil {
		t.Fatal("oversized central directory accepted")
	}
}

func TestPreflightInvalidOffset(t *testing.T) {
	filename := makeZIP(t, []string{"test.txt"})

	data, err := os.ReadFile(filename)
	if err != nil {
		t.Fatal(err)
	}

	offset := len(data) - 22

	binary.LittleEndian.PutUint32(
		data[offset+16:], 0x7fffffff,
	)

	if err := os.WriteFile(filename, data, 0600); err != nil {
		t.Fatal(err)
	}

	if err := PreflightZIP(filename); err == nil {
		t.Fatal("invalid directory offset accepted")
	}
}

func TestPreflightIncorrectEntryCount(t *testing.T) {
	filename := makeZIP(t, []string{"test.txt"})

	data, err := os.ReadFile(filename)
	if err != nil {
		t.Fatal(err)
	}

	offset := len(data) - 22

	binary.LittleEndian.PutUint16(data[offset+8:], 2)
	binary.LittleEndian.PutUint16(data[offset+10:], 2)

	if err := os.WriteFile(filename, data, 0600); err != nil {
		t.Fatal(err)
	}

	if err := PreflightZIP(filename); err == nil {
		t.Fatal("incorrect entry count accepted")
	}
}

func TestPreflightTruncatedZIP(t *testing.T) {
	filename := makeZIP(t, []string{"test.txt"})

	stat, err := os.Stat(filename)
	if err != nil {
		t.Fatal(err)
	}

	if err := os.Truncate(filename, stat.Size()-10); err != nil {
		t.Fatal(err)
	}

	if err := PreflightZIP(filename); err == nil {
		t.Fatal("truncated archive accepted")
	}
}

func TestPreflightAmbiguousEndRecord(t *testing.T) {
	filename := makeZIP(t, []string{"test.txt"})
	data, err := os.ReadFile(filename)
	if err != nil {
		t.Fatal(err)
	}
	end := len(data) - 22
	// The real end record accounts for the comment. A second signature
	// inside the comment has a shorter comment length than the bytes left.
	binary.LittleEndian.PutUint16(data[end+20:], 23)
	comment := make([]byte, 23)
	binary.LittleEndian.PutUint32(comment, 0x06054b50)
	if err := os.WriteFile(filename, append(data, comment...), 0600); err != nil {
		t.Fatal(err)
	}
	if err := PreflightZIP(filename); err == nil {
		t.Fatal("accepted archive with an ambiguous end record")
	}
}

func TestVerifyZIP64DirectoryOffset(t *testing.T) {
	filename := filepath.Join(t.TempDir(), "zip64.zip")
	file, err := os.Create(filename)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()

	// A sparse prefix exercises the 64-bit offset path with negligible
	// disk usage. SetOffset makes the local header offset absolute.
	const offset = 1 << 32
	if _, err := file.Seek(offset, io.SeekStart); err != nil {
		t.Fatal(err)
	}
	writer := zip.NewWriter(file)
	writer.SetOffset(offset)
	entry, err := writer.Create("file.txt")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := io.WriteString(entry, "ZIP64 test data"); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}

	info, err := VerifyZIP(context.Background(), filename)
	if err != nil {
		t.Fatal(err)
	}
	if info.Files != 1 || info.ExpandedBytes != uint64(len("ZIP64 test data")) {
		t.Fatalf("unexpected archive info: %+v", info)
	}
}

func TestPreflightLocalFilenameMismatch(t *testing.T) {
	filename := makeZIP(t, []string{"valid.txt"})
	file, err := os.OpenFile(filename, os.O_RDWR, 0600)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()

	if _, err := file.WriteAt([]byte("other.txt"), 30); err != nil {
		t.Fatal(err)
	}
	if err := PreflightZIP(filename); err == nil {
		t.Fatal("accepted inconsistent local filename")
	}
}

func TestPreflightZIP64EntryCount(t *testing.T) {
	filename := filepath.Join(t.TempDir(), "zip64-count.zip")
	file, err := os.Create(filename)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	writer := zip.NewWriter(file)
	for i := range 65536 {
		if _, err := writer.CreateHeader(&zip.FileHeader{
			Name: fmt.Sprintf("dir-%05d/", i), Method: zip.Store,
		}); err != nil {
			t.Fatal(err)
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	if err := PreflightZIP(filename); err != nil {
		t.Fatal(err)
	}
	reader, err := zip.OpenReader(filename)
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	if len(reader.File) != 65536 {
		t.Fatalf("archive/zip found %d entries", len(reader.File))
	}
}
