package database

import (
	"context"
	"database/sql"
	"fmt"
)

type PublicMod struct {
	Name          string `json:"name"`
	Slug          string `json:"slug"`
	Game          string `json:"game"`
	Category      string `json:"category"`
	CategoryLabel string `json:"category_label"`
	Username      string `json:"username"`
	Description   string `json:"description"`
	Downloads     int64  `json:"downloads"`
	Rating
	Versions []PublicVersion `json:"versions"`
}

type PublicVersion struct {
	ID            int64  `json:"id"`
	Version       string `json:"version"`
	Changelog     string `json:"changelog"`
	Size          int64  `json:"size_bytes"`
	SHA256        string `json:"sha256"`
	License       string `json:"license"`
	PCSX2         bool   `json:"pcsx2"`
	IncludesDumps bool   `json:"includes_dumps"`
	HasScreenshot bool   `json:"has_screenshot"`
	Pictures      int    `json:"pictures"`
}

// PictureURLs are the addresses of the version's pictures, in order.
func (v PublicVersion) PictureURLs() []string {
	urls := make([]string, v.Pictures)
	for i := range urls {
		urls[i] = fmt.Sprintf("/api/v1/versions/%d/screenshot", v.ID)
		if i > 0 {
			urls[i] += fmt.Sprintf("?picture=%d", i+1)
		}
	}
	return urls
}

func FindPublicMod(ctx context.Context, db *sql.DB, game, slug string) (PublicMod, error) {
	mod := PublicMod{Slug: slug}
	var votes, stars int64
	rows, err := db.QueryContext(ctx, `
		SELECT m.name, m.game, m.category, COALESCE(c.label,m.category), u.username, m.description,
		       COALESCE((SELECT n.downloads FROM mod_downloads n WHERE n.mod_id = m.id), 0), `+ratingColumns+`,
		       v.id, v.version, v.changelog, v.size_bytes, v.sha256,
		       COALESCE(p.license, ''), (SELECT COUNT(*) FROM version_pictures i WHERE i.version_id = v.id),
		       x.version_id IS NOT NULL, COALESCE(x.includes_dumps, 0)
		FROM mods m
 LEFT JOIN mod_categories c ON c.slug=m.category
		JOIN users u ON u.id = m.user_id
		JOIN mod_versions v ON v.mod_id = m.id
		LEFT JOIN version_presentation p ON p.version_id = v.id
		LEFT JOIN version_pcsx2 x ON x.version_id = v.id
		WHERE m.game = ? AND m.slug = ? AND m.status = 'approved' AND NOT EXISTS(SELECT 1 FROM mod_editor_state e WHERE e.mod_id=m.id AND e.hidden=1) AND v.status = 'approved'
		ORDER BY v.id DESC
	`, game, slug)
	if err != nil {
		return mod, err
	}
	defer rows.Close()
	for rows.Next() {
		var v PublicVersion
		if err := rows.Scan(&mod.Name, &mod.Game, &mod.Category, &mod.CategoryLabel, &mod.Username, &mod.Description, &mod.Downloads, &votes, &stars,
			&v.ID, &v.Version, &v.Changelog, &v.Size, &v.SHA256, &v.License, &v.Pictures, &v.PCSX2, &v.IncludesDumps); err != nil {
			return mod, err
		}
		v.HasScreenshot = v.Pictures > 0
		mod.Versions = append(mod.Versions, v)
	}
	if err := rows.Err(); err != nil {
		return mod, err
	}
	mod.Rating = newRating(votes, stars)
	if len(mod.Versions) == 0 {
		return mod, sql.ErrNoRows
	}
	return mod, nil
}
