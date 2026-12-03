package database

const PCSX2Schema = `
	CREATE TABLE IF NOT EXISTS version_pcsx2 (
		version_id INTEGER PRIMARY KEY REFERENCES mod_versions(id),
		includes_dumps INTEGER NOT NULL CHECK(includes_dumps IN (0, 1))
	);
`
