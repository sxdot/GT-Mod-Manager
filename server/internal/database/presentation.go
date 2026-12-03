package database

const VersionPresentationSchema = `
	CREATE TABLE IF NOT EXISTS version_presentation (
		version_id INTEGER PRIMARY KEY REFERENCES mod_versions(id),
		license TEXT NOT NULL DEFAULT '',
		screenshot_path TEXT UNIQUE,
		screenshot_size INTEGER NOT NULL DEFAULT 0
			CHECK((screenshot_path IS NULL AND screenshot_size = 0) OR
			      (screenshot_path IS NOT NULL AND screenshot_size > 0))
	);
`
