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
	-- The pictures after the first one, in order.
	CREATE TABLE IF NOT EXISTS version_screenshots (
		version_id INTEGER NOT NULL REFERENCES mod_versions(id),
		position INTEGER NOT NULL CHECK(position > 1),
		path TEXT NOT NULL UNIQUE,
		size INTEGER NOT NULL CHECK(size > 0),
		PRIMARY KEY(version_id, position)
	);
	-- Every picture of every version; position 1 is the first.
	CREATE VIEW IF NOT EXISTS version_pictures AS
		SELECT version_id, 1 AS position, screenshot_path AS path, screenshot_size AS size
		FROM version_presentation WHERE screenshot_path IS NOT NULL
		UNION ALL SELECT version_id, position, path, size FROM version_screenshots;
`
