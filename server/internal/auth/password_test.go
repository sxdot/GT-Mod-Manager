package auth

import "testing"

func TestPasswordHash(t *testing.T) {
	password := "example-test-password"

	hash, err := HashPassword(password)
	if err != nil {
		t.Fatal(err)
	}

	if hash == password {
		t.Fatal("password was not hashed")
	}

	if !VerifyPassword(password, hash) {
		t.Fatal("correct password rejected")
	}

	if VerifyPassword("incorrect-password", hash) {
		t.Fatal("incorrect password accepted")
	}
}

func TestShortPassword(t *testing.T) {
	if _, err := HashPassword("short"); err == nil {
		t.Fatal("short password accepted")
	}
}

func TestInvalidHash(t *testing.T) {
	if VerifyPassword("example-password", "invalid") {
		t.Fatal("invalid hash accepted")
	}
}

func TestSessionTokens(t *testing.T) {
	token1, hash1, err := GenerateSessionToken()
	if err != nil {
		t.Fatal(err)
	}

	token2, hash2, err := GenerateSessionToken()
	if err != nil {
		t.Fatal(err)
	}

	if token1 == token2 || hash1 == hash2 {
		t.Fatal("duplicate session token")
	}

	if HashSessionToken(token1) != hash1 {
		t.Fatal("session hash mismatch")
	}
}
