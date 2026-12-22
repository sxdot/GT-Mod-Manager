package database

import (
	"database/sql"
	"strings"
)

// Open opens the site's database with foreign keys and the busy timeout on for every connection it makes. Set once with
// PRAGMA, they held only for the first: a connection opened after a cancelled query had foreign keys off, so deleting a
// race left its signups and reminders behind.
func Open(path string) (*sql.DB, error) {
	sep := "?"
	if strings.Contains(path, "?") {
		sep = "&"
	}
	return sql.Open("sqlite", path+sep+"_pragma=foreign_keys(1)&_pragma=busy_timeout(5000)")
}
