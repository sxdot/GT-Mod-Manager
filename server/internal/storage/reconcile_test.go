package storage

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"testing"

	"gtmodmanager/server/internal/database"

	_ "modernc.org/sqlite"
)

func TestReconcilePreservesArchives(t *testing.T) {
	root := t.TempDir()
	manager, err := New(root, 1024, 4096, 0, 2)
	if err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", filepath.Join(root, "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	_, err = db.Exec("CREATE TABLE mod_versions (storage_path TEXT, size_bytes INTEGER); INSERT INTO mod_versions VALUES ('mods/upload-1.zip', 4);" + database.VersionPresentationSchema)
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"mods/upload-1.zip", "mods/upload-2.zip", "uploads/upload-1.zip", "uploads/manual.zip"} {
		if err := os.WriteFile(filepath.Join(root, name), []byte("data"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	ctx := context.Background()
	count, err := manager.Reconcile(ctx, db)
	if err != nil || count != 2 {
		t.Fatalf("reconciled %d files: %v", count, err)
	}
	defer manager.lock.Close()
	for _, name := range []string{"mods/upload-1.zip", "uploads/manual.zip"} {
		if _, err := os.Stat(filepath.Join(root, name)); err != nil {
			t.Fatal(err)
		}
	}
	for _, dir := range []string{"mods", "uploads"} {
		files, err := filepath.Glob(filepath.Join(root, "quarantine", dir, "orphan-*", "upload-*.zip"))
		if err != nil || len(files) != 1 {
			t.Fatalf("expected one quarantined archive in %s, got %v: %v", dir, files, err)
		}
	}
	used, err := manager.UsedBytes()
	if err != nil || used != 16 {
		t.Fatalf("expected storage usage to include quarantined files, got %d: %v", used, err)
	}
	second, err := New(root, 1024, 4096, 0, 2)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := second.Reconcile(ctx, db); err == nil {
		second.lock.Close()
		t.Fatal("second server acquired the upload storage lock")
	}
}
