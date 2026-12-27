package database

import (
	"context"
	"database/sql"
	"strings"
	"time"
)

type User struct {
	ID           int64  `json:"id"`
	Username     string `json:"username"`
	Email        string `json:"email"`
	PasswordHash string `json:"-"`
	Role         string `json:"role"`
	// Moderator: may review mod submissions and SpecII leaderboard times, though not edit the catalog or see analytics.
	Moderator bool `json:"moderator"`
}

// CanModerate: whether the user may review submissions and leaderboard times (administrators and moderators).
func (u *User) CanModerate() bool {
	return u != nil && (u.Role == "admin" || u.Moderator)
}

// MigrateUsers adds the moderator and trusted flags to a users table made before them. A trusted user's uploads are
// published without waiting for moderation. The usernames in trusted (the AUTO_APPROVE_USERS setting, which held the
// list before) get the flag when it is added, and never again: from then on the CMS decides.
func MigrateUsers(ctx context.Context, db *sql.DB, trusted []string) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, column := range []string{"moderator", "trusted"} {
		var n int
		if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM pragma_table_info('users') WHERE name = ?`, column).Scan(&n); err != nil {
			return err
		}
		if n > 0 {
			continue
		}
		if _, err := tx.ExecContext(ctx, `ALTER TABLE users ADD COLUMN `+column+` INTEGER NOT NULL DEFAULT 0`); err != nil {
			return err
		}
		if column != "trusted" {
			continue
		}
		for _, name := range trusted {
			if _, err := tx.ExecContext(ctx, `UPDATE users SET trusted = 1 WHERE username = ? COLLATE NOCASE`, strings.TrimSpace(name)); err != nil {
				return err
			}
		}
	}
	return tx.Commit()
}

// IsTrusted: whether the user's uploads are published without waiting for moderation.
func IsTrusted(ctx context.Context, db *sql.DB, userID int64) (bool, error) {
	var trusted bool
	err := db.QueryRowContext(ctx, `SELECT trusted FROM users WHERE id = ?`, userID).Scan(&trusted)
	return trusted, err
}

// SetModerator gives a user moderator access or takes it away; it reports whether such a user exists.
func SetModerator(ctx context.Context, db *sql.DB, username string, on bool) (bool, error) {
	result, err := db.ExecContext(ctx, `UPDATE users SET moderator = ? WHERE username = ? COLLATE NOCASE`, on, username)
	if err != nil {
		return false, err
	}
	n, err := result.RowsAffected()
	return n > 0, err
}

func CreateUser(
	ctx context.Context,
	db *sql.DB,
	username, email, passwordHash, role string,
) (int64, error) {
	result, err := db.ExecContext(ctx, `
		INSERT INTO users
		(username, email, password_hash, role)
		VALUES (?, ?, ?, ?)
	`, username, email, passwordHash, role)

	if err != nil {
		return 0, err
	}

	return result.LastInsertId()
}

func FindUser(
	ctx context.Context,
	db *sql.DB,
	identifier string,
) (*User, error) {
	var user User

	err := db.QueryRowContext(ctx, `
		SELECT id, username, email, password_hash, role, moderator
		FROM users
		WHERE username = ? COLLATE NOCASE
		   OR email = ? COLLATE NOCASE
		LIMIT 1
	`, identifier, identifier).Scan(
		&user.ID,
		&user.Username,
		&user.Email,
		&user.PasswordHash,
		&user.Role,
		&user.Moderator,
	)

	if err != nil {
		return nil, err
	}

	return &user, nil
}

func CreateSession(
	ctx context.Context,
	db *sql.DB,
	userID int64,
	tokenHash string,
	expires time.Time,
) error {
	_, err := db.ExecContext(ctx, `
		INSERT INTO sessions
		(token_hash, user_id, expires_at)
		VALUES (?, ?, ?)
	`, tokenHash, userID, expires.UTC().Format("2006-01-02 15:04:05"))

	return err
}

func FindSessionUser(
	ctx context.Context,
	db *sql.DB,
	tokenHash string,
) (*User, error) {
	var user User

	err := db.QueryRowContext(ctx, `
		SELECT u.id, u.username, u.email,
		       u.password_hash, u.role, u.moderator
		FROM sessions s
		JOIN users u ON u.id = s.user_id
		WHERE s.token_hash = ?
		  AND s.expires_at > CURRENT_TIMESTAMP
	`, tokenHash).Scan(
		&user.ID,
		&user.Username,
		&user.Email,
		&user.PasswordHash,
		&user.Role,
		&user.Moderator,
	)

	if err != nil {
		return nil, err
	}

	return &user, nil
}

func DeleteSession(
	ctx context.Context,
	db *sql.DB,
	tokenHash string,
) error {
	_, err := db.ExecContext(ctx, `
		DELETE FROM sessions WHERE token_hash = ?
	`, tokenHash)

	return err
}

func DeleteExpiredSessions(
	ctx context.Context,
	db *sql.DB,
) error {
	_, err := db.ExecContext(ctx, `
		DELETE FROM sessions
		WHERE expires_at <= CURRENT_TIMESTAMP
	`)

	return err
}

// SetPassword replaces a user's password hash and ends their sessions; it reports whether such a user exists.
func SetPassword(ctx context.Context, db *sql.DB, username, passwordHash string) (bool, error) {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	var id int64
	err = tx.QueryRowContext(ctx, `UPDATE users SET password_hash = ? WHERE username = ? COLLATE NOCASE RETURNING id`, passwordHash, username).Scan(&id)
	if err == sql.ErrNoRows {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if _, err = tx.ExecContext(ctx, `DELETE FROM sessions WHERE user_id = ?`, id); err != nil {
		return false, err
	}
	return true, tx.Commit()
}
