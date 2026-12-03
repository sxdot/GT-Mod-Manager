package database

const ModerationFeedbackSchema = `
	CREATE TABLE IF NOT EXISTS moderation_feedback (
		version_id INTEGER PRIMARY KEY REFERENCES moderation_decisions(version_id),
		reason TEXT NOT NULL
	);
`
