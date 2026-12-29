package api

import (
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"gtmodmanager/server/internal/database"
)

// The game's store lists each public mod once, at its newest approved version, with what its cards show.
func TestStore(t *testing.T) {
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	if _, err := db.Exec(testSchema + database.VersionPresentationSchema + database.PCSX2Schema + database.ModFoldersSchema + `
		CREATE TABLE IF NOT EXISTS mod_downloads (mod_id INTEGER PRIMARY KEY, downloads INTEGER NOT NULL DEFAULT 0);
		ALTER TABLE mod_versions ADD COLUMN created_at DATETIME;
		INSERT INTO users(id,username,email,password_hash,role) VALUES(1,'maker','a','x','contributor');
		INSERT INTO mods(id,user_id,name,slug,game,category,status) VALUES
			(1,1,'BMW M3','m3','gt4r','cars','approved'),(2,1,'Paris (GT4 Rebadged)','paris','gt4r','tracks','approved'),
			(3,1,'Private','private','gt4r','cars','approved'),(4,1,'Waiting','waiting','gt4r','cars','pending'),
			(5,1,'Three','three','gt3r','cars','approved');
		INSERT INTO mod_versions(id,mod_id,version,filename,storage_path,size_bytes,sha256,status,created_at) VALUES
			(1,1,'1.0','a','mods/1',4,'aa','approved','2026-12-01 10:00:00'),
			(2,1,'1.1','a','mods/2',5,'bb','approved','2026-12-20 10:30:00'),
			(3,1,'1.2','a','mods/3',6,'cc','pending','2026-12-21 10:00:00'),
			(4,2,'1.0','b','mods/4',7,'dd','approved',NULL),
			(5,3,'1.0','c','mods/5',4,'ee','approved',NULL),
			(6,4,'1.0','d','mods/6',4,'ff','pending',NULL),
			(7,5,'1.0','e','mods/7',4,'gg','approved',NULL);
		INSERT INTO mod_editor_state(mod_id,hidden) VALUES(3,1);
		INSERT INTO mod_downloads VALUES(1,41);
		INSERT INTO version_pcsx2 VALUES(4,0);
		INSERT INTO version_folders VALUES(1,'[{"id":"old"}]'),(2,'[{"id":"m3","cars":["m3"]}]');
		INSERT INTO version_presentation VALUES(2,'','mods/2.jpg',4);
		INSERT INTO version_screenshots VALUES(2,2,'mods/22.jpg',4)`); err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	(&DownloadAPI{Auth: &AuthAPI{DB: db}, DB: db}).RegisterRoutes(mux)
	get := func(path string) []database.StoreMod {
		t.Helper()
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, httptest.NewRequest("GET", path, nil))
		var answer struct {
			Mods []database.StoreMod `json:"mods"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &answer); w.Code != 200 || err != nil || answer.Mods == nil {
			t.Fatalf("%s: %d %v %s", path, w.Code, err, w.Body)
		}
		return answer.Mods
	}
	mods := get("/api/v1/store/gt4r")
	if len(mods) != 2 {
		t.Fatalf("got %+v", mods)
	}
	if m := mods[0]; m.Slug != "paris" || !m.PCSX2 || m.Collection != database.RebadgedCollection || m.Pictures != 0 || m.Updated != "" || m.Folders != nil {
		t.Errorf("got %+v", m)
	}
	if m := mods[1]; m.ModID != 1 || m.ID != 2 || m.Version != "1.1" || m.Size != 5 || m.SHA256 != "bb" || m.Author != "maker" ||
		m.Make != "bmw" || m.Downloads != 41 || m.Pictures != 2 || m.Updated != "2026-12-20T10:30:00Z" ||
		string(m.Folders) != `[{"id":"m3","cars":["m3"]}]` {
		t.Errorf("got %+v", m)
	}
	if mods := get("/api/v1/store/gt9"); len(mods) != 0 {
		t.Errorf("got %+v", mods)
	}
}
