package database

import (
	"context"
	"database/sql"
	"time"
)

type User struct {
	ID           int64  `json:"id"`
	Username     string `json:"username"`
	Email        string `json:"email"`
	PasswordHash string `json:"-"`
	Role         string `json:"role"`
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
		SELECT id, username, email, password_hash, role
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
		       u.password_hash, u.role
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
