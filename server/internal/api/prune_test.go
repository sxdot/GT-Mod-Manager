package api

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"gtmodmanager/server/internal/database"
)

func TestPruneOldCarVersions(t *testing.T) {
	ctx, dir := context.Background(), t.TempDir()
	db, err := sql.Open("sqlite", filepath.Join(dir, "prune.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	if _, err = db.Exec(`PRAGMA foreign_keys=ON;` + testSchema + database.VersionPresentationSchema + database.PCSX2Schema +
		database.CarPackagesSchema + `
		CREATE TABLE moderation_decisions (
			version_id INTEGER PRIMARY KEY REFERENCES mod_versions(id),
			admin_id INTEGER NOT NULL REFERENCES users(id), decision TEXT NOT NULL
		);` + database.ModerationFeedbackSchema + `
		INSERT INTO users(id,username,email,password_hash,role) VALUES(1,'a','a@example.com','x','admin');
		INSERT INTO mods(id,user_id,name,slug,game,category,status) VALUES
			(1,1,'Car','car','gt4r','cars','approved'),(2,1,'Skin','skin','gt4r','liveries','approved'),
			(3,1,'New','new','gt3r','cars','pending');
		INSERT INTO mod_versions(id,mod_id,version,filename,storage_path,size_bytes,sha256,status) VALUES
			(1,1,'1.0','c','mods/upload-1.zip',4,'a','approved'),
			(2,1,'1.1','c','mods/upload-2.zip',4,'b','rejected'),
			(3,1,'1.2','c','mods/upload-3.zip',4,'c','pending'),
			(4,1,'1.3','c','mods/upload-4.zip',4,'d','approved'),
			(5,1,'1.4','c','mods/upload-5.zip',4,'e','pending'),
			(6,2,'1.0','s','mods/upload-6.zip',4,'f','approved'),
			(7,2,'1.1','s','mods/upload-7.zip',4,'g','approved'),
			(8,3,'1.0','n','mods/upload-8.zip',4,'h','pending');
		INSERT INTO version_presentation VALUES(1,'MIT','mods/upload-1.jpg',4),(4,'MIT','mods/upload-4.jpg',4);
		INSERT INTO version_screenshots VALUES(1,2,'mods/upload-11.jpg',4),(4,2,'mods/upload-41.jpg',4);
		INSERT INTO version_pcsx2 VALUES(1,0);
		INSERT INTO moderation_decisions VALUES(2,1,'rejected');
		INSERT INTO moderation_feedback VALUES(2,'no');
		INSERT INTO car_packages VALUES('a',1,'car',4),('d',4,'car',4);
		INSERT INTO car_package_scans VALUES(1),(4);`); err != nil {
		t.Fatal(err)
	}
	if err = os.Mkdir(filepath.Join(dir, "mods"), 0700); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"upload-1.zip", "upload-2.zip", "upload-3.zip", "upload-4.zip", "upload-5.zip",
		"upload-6.zip", "upload-7.zip", "upload-8.zip", "upload-1.jpg", "upload-4.jpg", "upload-11.jpg", "upload-41.jpg"} {
		if err = os.WriteFile(filepath.Join(dir, "mods", name), []byte("data"), 0600); err != nil {
			t.Fatal(err)
		}
	}

	report, err := PruneAllOldCarVersions(ctx, db, dir, false)
	if err != nil || len(report) != 1 || report[0].ID != 1 || report[0].Versions != 2 || report[0].Bytes != 8 {
		t.Fatal("dry run", report, err)
	}
	var n int
	if err = db.QueryRow("SELECT COUNT(*) FROM mod_versions").Scan(&n); err != nil || n != 8 {
		t.Fatal("dry run deleted versions", n, err)
	}
	if _, err = PruneAllOldCarVersions(ctx, db, dir, true); err != nil {
		t.Fatal(err)
	}

	ids := func(query string) []int64 {
		t.Helper()
		rows, err := db.Query(query)
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		var out []int64
		for rows.Next() {
			var id int64
			if err = rows.Scan(&id); err != nil {
				t.Fatal(err)
			}
			out = append(out, id)
		}
		return out
	}
	// The pending 1.2 waits for a moderator; the liveries mod and the
	// unapproved car keep everything.
	if got := ids("SELECT id FROM mod_versions ORDER BY id"); !slices.Equal(got, []int64{3, 4, 5, 6, 7, 8}) {
		t.Fatal("versions left", got)
	}
	for table, want := range map[string][]int64{
		"version_presentation": {4}, "version_screenshots": {4}, "version_pcsx2": nil, "moderation_decisions": nil,
		"moderation_feedback": nil, "car_packages": {4}, "car_package_scans": {4},
	} {
		if got := ids("SELECT version_id FROM " + table + " ORDER BY version_id"); !slices.Equal(got, want) {
			t.Fatal(table, got, want)
		}
	}
	left, err := os.ReadDir(filepath.Join(dir, "mods"))
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, e := range left {
		names = append(names, e.Name())
	}
	if want := []string{"upload-3.zip", "upload-4.jpg", "upload-4.zip", "upload-41.jpg", "upload-5.zip", "upload-6.zip",
		"upload-7.zip", "upload-8.zip"}; !slices.Equal(names, want) {
		t.Fatal("files left", names)
	}
	if report, err = PruneAllOldCarVersions(ctx, db, dir, true); err != nil || len(report) != 0 {
		t.Fatal("second run", report, err)
	}
}
