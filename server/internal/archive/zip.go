package archive

import (
	"archive/zip"
	"context"
	"fmt"
	"os"
	"path"
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	MaxEntries                 = 100000
	MaxExpandedBytes    uint64 = 32 * 1024 * 1024 * 1024
	MaxCompressionRatio uint64 = 1000
)

type ZipInfo struct {
	Files         int
	ExpandedBytes uint64
}

func ValidateZIP(filename string) (ZipInfo, error) {
	return validateZIP(context.Background(), filename)
}

func validateZIP(ctx context.Context, filename string) (ZipInfo, error) {
	var info ZipInfo

	if err := preflightZIP(ctx, filename); err != nil {
		return info, err
	}

	reader, err := zip.OpenReader(filename)
	if err != nil {
		return info, fmt.Errorf("invalid ZIP archive: %w", err)
	}
	defer reader.Close()

	if len(reader.File) == 0 {
		return info, fmt.Errorf("archive is empty")
	}

	if len(reader.File) > MaxEntries {
		return info, fmt.Errorf("archive contains too many entries")
	}

	seen := make(map[string]bool)

	for _, file := range reader.File {
		if err := ctx.Err(); err != nil {
			return info, err
		}
		name := file.Name

		if name == "" || len(name) > 1024 || !utf8.ValidString(name) ||
			strings.ContainsAny(name, "\\:") ||
			strings.HasPrefix(name, "/") {
			return info, fmt.Errorf("unsafe archive path")
		}

		for _, ch := range name {
			if unicode.IsControl(ch) {
				return info, fmt.Errorf("invalid archive path")
			}
		}

		for _, component := range strings.Split(
			strings.TrimSuffix(name, "/"), "/",
		) {
			if component == "" ||
				component == "." ||
				component == ".." ||
				strings.HasSuffix(component, ".") ||
				strings.HasSuffix(component, " ") ||
				strings.ContainsAny(component, `<>|?*"`) {
				return info, fmt.Errorf("unsafe archive path")
			}

			base := strings.ToUpper(
				strings.TrimRight(strings.SplitN(component, ".", 2)[0], " "),
			)

			switch base {
			case "CON", "PRN", "AUX", "NUL", "CONIN$", "CONOUT$",
				"COM¹", "COM²", "COM³", "LPT¹", "LPT²", "LPT³",
				"COM1", "COM2", "COM3", "COM4",
				"COM5", "COM6", "COM7", "COM8", "COM9",
				"LPT1", "LPT2", "LPT3", "LPT4",
				"LPT5", "LPT6", "LPT7", "LPT8", "LPT9":
				return info, fmt.Errorf("reserved Windows filename")
			}
		}

		key := strings.ToLower(path.Clean(name))

		if seen[key] {
			return info, fmt.Errorf("duplicate archive path")
		}

		seen[key] = true

		mode := file.Mode()

		if mode&os.ModeSymlink != 0 {
			return info, fmt.Errorf("symbolic links are not allowed")
		}

		if !mode.IsRegular() && !mode.IsDir() {
			return info, fmt.Errorf("unsupported file type")
		}

		if file.Flags&1 != 0 {
			return info, fmt.Errorf("encrypted archives are not supported")
		}

		if mode.IsDir() {
			if !strings.HasSuffix(name, "/") {
				return info, fmt.Errorf("directory path must end in a slash")
			}
			continue
		}

		if file.Method != zip.Store &&
			file.Method != zip.Deflate {
			return info, fmt.Errorf("unsupported compression method")
		}

		if file.UncompressedSize64 >
			MaxExpandedBytes-info.ExpandedBytes {
			return info, fmt.Errorf("expanded archive exceeds size limit")
		}

		if file.UncompressedSize64 > 0 {
			if file.CompressedSize64 == 0 ||
				file.UncompressedSize64/file.CompressedSize64 >
					MaxCompressionRatio {
				return info, fmt.Errorf("excessive compression ratio")
			}
		}

		info.Files++
		info.ExpandedBytes += file.UncompressedSize64
	}

	if info.Files == 0 {
		return info, fmt.Errorf("archive contains no files")
	}

	return info, nil
}
