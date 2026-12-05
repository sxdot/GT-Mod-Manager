package installer

import (
	"archive/zip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"gtmodmanager/server/internal/archive"
)

// MaxUpdateBytes bounds a downloaded GT Mod Manager release package.
const MaxUpdateBytes = 1 << 30

// ExtractUpdate checks a GT Mod Manager release ZIP (the Windows package) against its SHA-256 and unpacks it into
// dest, a folder that must not exist yet. The desktop app then moves the unpacked files over its own.
func ExtractUpdate(ctx context.Context, archivePath, checksum, dest string) error {
	if !checksumPattern.MatchString(checksum) || dest == "" {
		return fmt.Errorf("an update needs its package, SHA-256 and destination")
	}
	input, err := os.Open(archivePath)
	if err != nil {
		return err
	}
	info, err := input.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() < 1 || info.Size() > MaxUpdateBytes {
		input.Close()
		return fmt.Errorf("invalid update package or size")
	}
	hash := sha256.New()
	n, copyErr := io.Copy(hash, io.LimitReader(input, MaxUpdateBytes+1))
	input.Close()
	if copyErr != nil || n != info.Size() || hex.EncodeToString(hash.Sum(nil)) != checksum {
		return fmt.Errorf("the update package failed SHA-256 verification")
	}
	if _, err := archive.VerifyZIP(ctx, archivePath); err != nil {
		return err
	}
	reader, err := zip.OpenReader(archivePath)
	if err != nil {
		return err
	}
	defer reader.Close()
	app := false
	for _, entry := range reader.File {
		if strings.EqualFold(entry.Name, "gtmodmanager.exe") || entry.Name == "gtmodmanager" {
			app = true
		}
	}
	if !app {
		return fmt.Errorf("the update package does not hold GT Mod Manager")
	}
	if err := os.Mkdir(dest, 0755); err != nil {
		return err
	}
	root, err := os.OpenRoot(dest)
	if err != nil {
		return err
	}
	defer root.Close()
	for _, entry := range reader.File {
		if err := ctx.Err(); err != nil {
			return err
		}
		if entry.FileInfo().IsDir() {
			continue
		}
		if err := extractEntry(root, filepath.FromSlash(entry.Name), entry); err != nil {
			return err
		}
	}
	return nil
}
