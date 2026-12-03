package storage

import (
	"os"
	"path/filepath"
	"testing"
)

func TestUploadLimit(t *testing.T) {
	m, err := New(t.TempDir(), 100, 200, 0, 2)
	if err != nil {
		t.Fatal(err)
	}

	if _, err := m.Reserve(101); err == nil {
		t.Fatal("oversized upload accepted")
	}
}

func TestConcurrentUploads(t *testing.T) {
	m, err := New(t.TempDir(), 100, 300, 0, 2)
	if err != nil {
		t.Fatal(err)
	}

	first, err := m.Reserve(100)
	if err != nil {
		t.Fatal(err)
	}
	defer first()

	second, err := m.Reserve(100)
	if err != nil {
		t.Fatal(err)
	}
	defer second()

	if _, err := m.Reserve(100); err == nil {
		t.Fatal("third concurrent upload accepted")
	}

	first()

	third, err := m.Reserve(100)
	if err != nil {
		t.Fatal(err)
	}
	defer third()
}

func TestStorageQuota(t *testing.T) {
	m, err := New(t.TempDir(), 100, 150, 0, 2)
	if err != nil {
		t.Fatal(err)
	}

	release, err := m.Reserve(100)
	if err != nil {
		t.Fatal(err)
	}
	defer release()

	if _, err := m.Reserve(100); err == nil {
		t.Fatal("storage quota exceeded")
	}
}

func TestExistingFiles(t *testing.T) {
	m, err := New(t.TempDir(), 100, 150, 0, 2)
	if err != nil {
		t.Fatal(err)
	}

	err = os.WriteFile(
		filepath.Join(m.DataDir, "mods", "existing.zip"),
		make([]byte, 100),
		0600,
	)

	if err != nil {
		t.Fatal(err)
	}

	used, err := m.UsedBytes()
	if err != nil {
		t.Fatal(err)
	}

	if used != 100 {
		t.Fatalf("expected 100 bytes, got %d", used)
	}

	if _, err := m.Reserve(100); err == nil {
		t.Fatal("existing files ignored by quota")
	}
}

func TestDiskReserve(t *testing.T) {
	m, err := New(t.TempDir(), 100, 200, 1<<60, 2)
	if err != nil {
		t.Fatal(err)
	}

	if _, err := m.Reserve(100); err == nil {
		t.Fatal("minimum free space ignored")
	}
}
