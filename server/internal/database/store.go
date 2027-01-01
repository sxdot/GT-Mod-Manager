package database

import (
	"context"
	"database/sql"
	"encoding/json"
)

// ModFoldersSchema: what folders the game makes of each version's archive (internal/modfolders), as JSON. (No foreign key: a deleted
// version's row names nothing, and its number is never used again.)
const ModFoldersSchema = `
CREATE TABLE IF NOT EXISTS version_folders (version_id INTEGER PRIMARY KEY, folders TEXT NOT NULL);
`

// ArchivesWithoutFolders gives the approved GT4 archives not looked into yet: each mod's newest version only, as the store lists it.
func ArchivesWithoutFolders(ctx context.Context, db *sql.DB) ([]StoredArchive, error) {
	rows, err := db.QueryContext(ctx, `SELECT v.id, v.storage_path, v.size_bytes FROM mods m
 JOIN mod_versions v ON v.id = (SELECT MAX(n.id) FROM mod_versions n WHERE n.mod_id = m.id AND n.status = 'approved')
 WHERE m.game='gt4r' AND m.status='approved' AND NOT EXISTS(SELECT 1 FROM version_folders f WHERE f.version_id=v.id) ORDER BY v.id DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []StoredArchive
	for rows.Next() {
		var a StoredArchive
		if err := rows.Scan(&a.VersionID, &a.Path, &a.Size); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

func SaveModFolders(ctx context.Context, db *sql.DB, version int64, folders []byte) error {
	_, err := db.ExecContext(ctx, `INSERT OR REPLACE INTO version_folders(version_id,folders) VALUES(?,?)`, version, string(folders))
	return err
}

// StoreMod is a mod as a game's own store lists it: its newest public version, without the description (the game asks
// for one mod's when the player looks at it).
type StoreMod struct {
	ModID         int64  `json:"mod_id"`
	ID            int64  `json:"id"` // the version's
	Slug          string `json:"slug"`
	Name          string `json:"name"`
	Game          string `json:"game"`
	Category      string `json:"category"`
	CategoryLabel string `json:"category_label"`
	Collection    string `json:"collection,omitempty"`
	Make          string `json:"make,omitempty"`
	MakeLabel     string `json:"make_label,omitempty"`
	Author        string `json:"author"`
	Version       string `json:"version"`
	Size          int64  `json:"size_bytes"`
	SHA256        string `json:"sha256"`
	PCSX2         bool   `json:"pcsx2"`
	IncludesDumps bool   `json:"includes_dumps"`
	Downloads     int64  `json:"downloads"`
	Pictures      int    `json:"pictures"`
	Updated       string `json:"updated"` // when the version was uploaded, UTC
	Rating
	// The version's folders (modfolders.Folder); left out until its archive was looked into.
	Folders json.RawMessage `json:"folders,omitempty"`
}

// StoreMods returns every public mod of a game in the order of sort (SortRated ...), newest first without one.
func StoreMods(ctx context.Context, db *sql.DB, game, sort string) ([]StoreMod, error) {
	order, ok := catalogOrders[sort]
	if !ok {
		order = "v.id DESC"
	}
	rows, err := db.QueryContext(ctx, `
		SELECT m.id, v.id, m.slug, m.name, m.game, m.category, COALESCE(c.label, m.category),
		       gtmods_collection(m.name), gtmods_make(m.name), u.username, v.version, v.size_bytes, v.sha256,
		       x.version_id IS NOT NULL, COALESCE(x.includes_dumps, 0),
		       COALESCE((SELECT n.downloads FROM mod_downloads n WHERE n.mod_id = m.id), 0),
		       (SELECT COUNT(*) FROM version_pictures p WHERE p.version_id = v.id),
		       COALESCE(strftime('%Y-%m-%dT%H:%M:%SZ', v.created_at), ''),
		       COALESCE(f.folders, ''), `+ratingColumns+`
		FROM mods m
		JOIN users u ON u.id = m.user_id
		JOIN mod_versions v ON v.id = (SELECT MAX(n.id) FROM mod_versions n WHERE n.mod_id = m.id AND n.status = 'approved')
		LEFT JOIN mod_categories c ON c.slug = m.category
		LEFT JOIN version_pcsx2 x ON x.version_id = v.id
		LEFT JOIN version_folders f ON f.version_id = v.id
		WHERE m.game = ? AND m.status = 'approved'
		  AND NOT EXISTS(SELECT 1 FROM mod_editor_state e WHERE e.mod_id = m.id AND e.hidden = 1)
		ORDER BY `+order, game)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	mods := []StoreMod{}
	for rows.Next() {
		var m StoreMod
		var folders string
		var votes, stars int64
		if err := rows.Scan(&m.ModID, &m.ID, &m.Slug, &m.Name, &m.Game, &m.Category, &m.CategoryLabel, &m.Collection, &m.Make,
			&m.Author, &m.Version, &m.Size, &m.SHA256, &m.PCSX2, &m.IncludesDumps, &m.Downloads, &m.Pictures, &m.Updated, &folders, &votes, &stars); err != nil {
			return nil, err
		}
		if folders != "" {
			m.Folders = json.RawMessage(folders)
		}
		m.Rating = newRating(votes, stars)
		m.MakeLabel = MakeLabel(m.Make)
		mods = append(mods, m)
	}
	return mods, rows.Err()
}
