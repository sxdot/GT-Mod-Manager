package archive

import (
	"context"
	"testing"
)

func TestVerifyValidZIP(t *testing.T) {
	filename := makeZIP(t, []string{
		"textures/car.png",
		"README.txt",
	})

	info, err := VerifyZIP(context.Background(), filename)

	if err != nil {
		t.Fatal(err)
	}

	if info.Files != 2 {
		t.Fatal("incorrect file count")
	}
}

func TestFileDirectoryConflict(t *testing.T) {
	filename := makeZIP(t, []string{
		"textures",
		"textures/car.png",
	})

	if _, err := VerifyZIP(
		context.Background(), filename,
	); err == nil {
		t.Fatal("file-directory conflict accepted")
	}
}

func TestCancelledVerification(t *testing.T) {
	filename := makeZIP(t, []string{"test.txt"})

	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	if _, err := VerifyZIP(ctx, filename); err == nil {
		t.Fatal("cancelled verification accepted")
	}
}
