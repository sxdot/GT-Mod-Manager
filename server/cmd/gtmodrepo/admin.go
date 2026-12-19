package main

import (
	"context"
	"database/sql"
	"fmt"
	"net/mail"
	"os"
	"regexp"
	"strings"
	"syscall"

	"gtmodmanager/server/internal/auth"
	"gtmodmanager/server/internal/database"

	"golang.org/x/term"
)

func createAdmin(db *sql.DB, args []string) error {
	if len(args) != 2 {
		return fmt.Errorf(
			"usage: gtmodrepo create-admin <username> <email>",
		)
	}

	username := strings.TrimSpace(args[0])
	email := strings.ToLower(strings.TrimSpace(args[1]))

	validUsername := regexp.MustCompile(
		`^[a-zA-Z0-9_-]{3,32}$`,
	)

	if !validUsername.MatchString(username) {
		return fmt.Errorf("invalid username")
	}

	address, err := mail.ParseAddress(email)
	if err != nil || address.Address != email {
		return fmt.Errorf("invalid email address")
	}

	fmt.Print("Administrator password: ")

	password, err := term.ReadPassword(int(syscall.Stdin))
	fmt.Println()

	if err != nil {
		return err
	}

	fmt.Print("Confirm password: ")

	confirmation, err := term.ReadPassword(int(syscall.Stdin))
	fmt.Println()

	if err != nil {
		return err
	}

	if string(password) != string(confirmation) {
		return fmt.Errorf("passwords do not match")
	}

	hash, err := auth.HashPassword(string(password))
	if err != nil {
		return err
	}

	id, err := database.CreateUser(
		context.Background(),
		db,
		username,
		email,
		hash,
		"admin",
	)

	if err != nil {
		return fmt.Errorf("could not create administrator: %w", err)
	}

	fmt.Fprintf(
		os.Stdout,
		"Administrator %s created successfully (ID: %d)\n",
		username,
		id,
	)

	return nil
}

// setModerator: gtmodrepo set-moderator <username> on|off
func setModerator(db *sql.DB, args []string) error {
	if len(args) != 2 || (args[1] != "on" && args[1] != "off") {
		return fmt.Errorf("usage: gtmodrepo set-moderator <username> on|off")
	}
	found, err := database.SetModerator(context.Background(), db, strings.TrimSpace(args[0]), args[1] == "on")
	if err != nil {
		return err
	}
	if !found {
		return fmt.Errorf("no user named %q", args[0])
	}
	fmt.Printf("%s: moderator %s\n", args[0], args[1])
	return nil
}

// setPassword: gtmodrepo set-password <username>. Asks for the new password twice and signs the user out everywhere,
// for someone who has forgotten theirs (the site has no reset by email).
func setPassword(db *sql.DB, args []string) error {
	if len(args) != 1 {
		return fmt.Errorf("usage: gtmodrepo set-password <username>")
	}
	username := strings.TrimSpace(args[0])
	fmt.Printf("New password for %s: ", username)
	password, err := term.ReadPassword(int(syscall.Stdin))
	fmt.Println()
	if err != nil {
		return err
	}
	fmt.Print("Confirm password: ")
	confirmation, err := term.ReadPassword(int(syscall.Stdin))
	fmt.Println()
	if err != nil {
		return err
	}
	if string(password) != string(confirmation) {
		return fmt.Errorf("passwords do not match")
	}
	hash, err := auth.HashPassword(string(password))
	if err != nil {
		return err
	}
	found, err := database.SetPassword(context.Background(), db, username, hash)
	if err != nil {
		return err
	}
	if !found {
		return fmt.Errorf("no user named %q", username)
	}
	fmt.Printf("Password for %s changed; their old sessions were signed out\n", username)
	return nil
}
