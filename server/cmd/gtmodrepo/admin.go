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
