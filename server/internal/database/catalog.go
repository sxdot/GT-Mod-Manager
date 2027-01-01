package database

import (
	"context"
	"database/sql"
)

type CatalogVersion struct {
	ID            int64  `json:"id"`
	Slug          string `json:"slug"`
	Name          string `json:"name"`
	Game          string `json:"game"`
	Category      string `json:"category"`
	CategoryLabel string `json:"category_label"`
	Description   string `json:"description"`
	Size          int64  `json:"size_bytes"`
	SHA256        string `json:"sha256"`
	PCSX2         bool   `json:"pcsx2"`
	IncludesDumps bool   `json:"includes_dumps"`
	Version       string `json:"version"`
	Make          string `json:"make,omitempty"`
	MakeLabel     string `json:"make_label,omitempty"`
	Collection    string `json:"collection,omitempty"`
	Downloads     int64  `json:"downloads"`
	ScreenshotID  int64  `json:"-"` // the newest version with a picture, or 0
	Rating
}

// CatalogFilter narrows the public catalog; empty fields match everything.
type CatalogFilter struct {
	Game, Category, Make, Collection, Search string
	User                                     string // who uploaded it
}

// Catalog returns one page of 50 public mods, newest first, and the cursor of the next page (0 at the end).
func Catalog(ctx context.Context, db *sql.DB, f CatalogFilter, before int64) ([]CatalogVersion, int64, error) {
	return CatalogPage(ctx, db, f, before, 50)
}

// How SortedCatalog orders the mods; anything else is newest first.
const (
	SortRated   = "rated"   // best liked
	SortPopular = "popular" // most downloads
	SortName    = "name"
	SortOldest  = "oldest"
)

// A mod's place in time is its newest version's, so an update brings it to the front of the newest.
var catalogOrders = map[string]string{
	SortRated:   ratingOrder + " DESC, v.id DESC",
	SortPopular: "COALESCE((SELECT n.downloads FROM mod_downloads n WHERE n.mod_id = m.id), 0) DESC, v.id DESC",
	SortName:    "m.name COLLATE NOCASE, v.id DESC",
	SortOldest:  "v.id",
}

// KnownSort is whether an order can be asked for; "" is newest first.
func KnownSort(sort string) bool { return sort == "" || catalogOrders[sort] != "" }

const catalogColumns = `
		SELECT v.id, m.slug, m.name, m.game, m.category, COALESCE(c.label,m.category), m.description, v.version, v.size_bytes, v.sha256,
		       x.version_id IS NOT NULL, COALESCE(x.includes_dumps, 0), gtmods_make(m.name), gtmods_collection(m.name),
		       COALESCE((SELECT n.downloads FROM mod_downloads n WHERE n.mod_id = m.id), 0),
		       COALESCE((SELECT MAX(p.version_id) FROM version_presentation p JOIN mod_versions pv ON pv.id = p.version_id
		                 WHERE pv.mod_id = m.id AND pv.status = 'approved' AND p.screenshot_path IS NOT NULL), 0),
		       ` + ratingColumns

// catalogRows: the newest public version of each mod the filter lets through (catalogArgs).
const catalogRows = `
		FROM mod_versions v JOIN mods m ON m.id = v.mod_id
 LEFT JOIN mod_categories c ON c.slug=m.category
		LEFT JOIN version_pcsx2 x ON x.version_id = v.id
		WHERE m.status = 'approved' AND NOT EXISTS(SELECT 1 FROM mod_editor_state e WHERE e.mod_id=m.id AND e.hidden=1) AND v.status = 'approved'
		  AND NOT EXISTS (
		      SELECT 1 FROM mod_versions newer
		      WHERE newer.mod_id = m.id AND newer.status = 'approved' AND newer.id > v.id
		  )
		  AND (? = '' OR m.game = ?)
		  AND (? = '' OR (m.category = ? AND (? <> '' OR gtmods_collection(m.name) = '')))
		  AND (? = '' OR gtmods_make(m.name) = ?)
		  AND (? = '' OR gtmods_collection(m.name) = ?)
		  AND (? = '' OR instr(lower(m.name || ' ' || m.description), lower(?)) > 0)
		  AND (? = '' OR m.user_id = (SELECT u.id FROM users u WHERE u.username = ? COLLATE NOCASE))
`

func catalogArgs(f CatalogFilter) []any {
	return []any{f.Game, f.Game, f.Category, f.Category, f.Collection, f.Make, f.Make, f.Collection, f.Collection, f.Search, f.Search, f.User, f.User}
}

// CatalogPage is Catalog with up to limit mods.
func CatalogPage(ctx context.Context, db *sql.DB, f CatalogFilter, before int64, limit int) ([]CatalogVersion, int64, error) {
	mods, err := scanCatalog(ctx, db, catalogColumns+catalogRows+` AND (? = 0 OR v.id < ?) ORDER BY v.id DESC LIMIT ?`,
		append(catalogArgs(f), before, before, limit+1))
	if err != nil {
		return nil, 0, err
	}
	var next int64
	if len(mods) > limit {
		mods = mods[:limit]
		next = mods[len(mods)-1].ID
	}
	return mods, next, nil
}

// SortedCatalog returns up to limit public mods after the first skip ones, and how many there are in all.
func SortedCatalog(ctx context.Context, db *sql.DB, f CatalogFilter, sort string, skip, limit int) ([]CatalogVersion, int, error) {
	order, ok := catalogOrders[sort]
	if !ok {
		order = "v.id DESC"
	}
	var total int
	if err := db.QueryRowContext(ctx, `SELECT COUNT(*)`+catalogRows, catalogArgs(f)...).Scan(&total); err != nil {
		return nil, 0, err
	}
	mods, err := scanCatalog(ctx, db, catalogColumns+catalogRows+` ORDER BY `+order+` LIMIT ? OFFSET ?`, append(catalogArgs(f), limit, skip))
	return mods, total, err
}

func scanCatalog(ctx context.Context, db *sql.DB, query string, args []any) ([]CatalogVersion, error) {
	rows, err := db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	mods := make([]CatalogVersion, 0)
	for rows.Next() {
		var v CatalogVersion
		var votes, stars int64
		if err := rows.Scan(&v.ID, &v.Slug, &v.Name, &v.Game, &v.Category, &v.CategoryLabel, &v.Description, &v.Version, &v.Size, &v.SHA256, &v.PCSX2, &v.IncludesDumps, &v.Make, &v.Collection, &v.Downloads, &v.ScreenshotID, &votes, &stars); err != nil {
			return nil, err
		}
		v.MakeLabel = MakeLabel(v.Make)
		v.Rating = newRating(votes, stars)
		mods = append(mods, v)
	}
	return mods, rows.Err()
}

// PublicModCounts returns how many mods each game shows publicly: approved, not hidden,
// with at least one approved version (the same rule the catalog uses). GT4 Rebadged mods are left out: they are
// rebadges of cars already counted, so they do not add to the home page totals.
func PublicModCounts(ctx context.Context, db *sql.DB) (map[string]int, error) {
	rows, err := db.QueryContext(ctx, `
		SELECT m.game, COUNT(*) FROM mods m
		WHERE m.status = 'approved' AND NOT EXISTS(SELECT 1 FROM mod_editor_state e WHERE e.mod_id=m.id AND e.hidden=1)
		  AND EXISTS(SELECT 1 FROM mod_versions v WHERE v.mod_id=m.id AND v.status='approved')
		  AND gtmods_collection(m.name) != ?
		GROUP BY m.game`, RebadgedCollection)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	counts := map[string]int{}
	for rows.Next() {
		var game string
		var n int
		if err := rows.Scan(&game, &n); err != nil {
			return nil, err
		}
		counts[game] = n
	}
	return counts, rows.Err()
}

// Uploader is someone with public mods.
type Uploader struct {
	Username string
	ModCount int
}

// Uploaders returns everyone with public mods, alphabetically; game narrows it to one game's mods unless empty.
func Uploaders(ctx context.Context, db *sql.DB, game string) ([]Uploader, error) {
	rows, err := db.QueryContext(ctx, `
		SELECT u.username, COUNT(*) FROM mods m JOIN users u ON u.id = m.user_id
		WHERE `+publicModFilter+` AND (? = '' OR m.game = ?)
		GROUP BY u.id ORDER BY u.username COLLATE NOCASE`, game, game)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Uploader
	for rows.Next() {
		var u Uploader
		if err := rows.Scan(&u.Username, &u.ModCount); err != nil {
			return nil, err
		}
		out = append(out, u)
	}
	return out, rows.Err()
}
