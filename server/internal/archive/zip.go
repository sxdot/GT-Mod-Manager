package archive

import (
	"archive/zip"
	"context"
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
		return info, invalid("not a valid ZIP archive: " + err.Error())
	}
	defer reader.Close()

	if len(reader.File) == 0 {
		return info, invalid("archive is empty")
	}

	if len(reader.File) > MaxEntries {
		return info, invalid("archive contains too many entries")
	}

	seen := make(map[string]bool)

	for _, file := range reader.File {
		if err := ctx.Err(); err != nil {
			return info, err
		}
		name := file.Name

		if err := checkEntryName(name); err != nil {
			return info, err
		}

		key := strings.ToLower(path.Clean(name))

		if seen[key] {
			return info, rejectEntry(name, "appears twice in the archive (names are compared ignoring case)")
		}

		seen[key] = true

		mode := file.Mode()

		if mode&os.ModeSymlink != 0 {
			return info, rejectEntry(name, "symbolic links are not allowed")
		}

		if !mode.IsRegular() && !mode.IsDir() {
			return info, rejectEntry(name, "is not a regular file or folder")
		}

		if file.Flags&1 != 0 {
			return info, rejectEntry(name, "is encrypted; password-protected archives are not supported")
		}

		if mode.IsDir() {
			if !strings.HasSuffix(name, "/") {
				return info, rejectEntry(name, "folder entry name must end in a slash")
			}
			continue
		}

		if file.Method != zip.Store &&
			file.Method != zip.Deflate {
			return info, rejectEntry(name, "uses an unsupported compression method (use Store or Deflate)")
		}

		if file.UncompressedSize64 >
			MaxExpandedBytes-info.ExpandedBytes {
			return info, rejectEntry(name, "takes the unpacked archive over the 32 GiB limit")
		}

		if file.UncompressedSize64 > 0 {
			if file.CompressedSize64 == 0 ||
				file.UncompressedSize64/file.CompressedSize64 >
					MaxCompressionRatio {
				return info, rejectEntry(name, "has an excessive compression ratio (possible zip bomb)")
			}
		}

		info.Files++
		info.ExpandedBytes += file.UncompressedSize64
	}

	if info.Files == 0 {
		return info, invalid("archive contains no files")
	}

	return info, nil
}

var windowsReserved = map[string]bool{
	"CON": true, "PRN": true, "AUX": true, "NUL": true,
	"CONIN$": true, "CONOUT$": true,
	"COM¹": true, "COM²": true, "COM³": true,
	"LPT¹": true, "LPT²": true, "LPT³": true,
	"COM1": true, "COM2": true, "COM3": true, "COM4": true, "COM5": true,
	"COM6": true, "COM7": true, "COM8": true, "COM9": true,
	"LPT1": true, "LPT2": true, "LPT3": true, "LPT4": true, "LPT5": true,
	"LPT6": true, "LPT7": true, "LPT8": true, "LPT9": true,
}

// checkEntryName applies the path rules to one entry and says which rule it
// breaks. The rules keep every entry inside the install folder and valid on
// Windows, Linux and Android.
func checkEntryName(name string) error {
	switch {
	case name == "":
		return invalid("archive contains an entry with an empty name")
	case len(name) > 1024:
		return rejectEntry(name, "path is longer than 1024 bytes")
	case !utf8.ValidString(name):
		return rejectEntry(name, "name is not valid UTF-8; re-create the ZIP with a tool that stores UTF-8 names (7-Zip, or Windows 11 Explorer)")
	case strings.Contains(name, "\\"):
		return rejectEntry(name, `uses "\" as a folder separator; folders in a ZIP must be separated by "/"`)
	case strings.HasPrefix(name, "/"):
		return rejectEntry(name, "is an absolute path")
	case strings.Contains(name, ":"):
		return rejectEntry(name, `contains ":" (drive letters and alternate data streams are not allowed)`)
	}

	for _, ch := range name {
		if unicode.IsControl(ch) {
			return rejectEntry(name, "contains a control character")
		}
	}

	for _, component := range strings.Split(strings.TrimSuffix(name, "/"), "/") {
		switch {
		case component == "":
			return rejectEntry(name, `contains an empty folder name ("//")`)
		case component == "." || component == "..":
			return rejectEntry(name, "contains a %q path component", component)
		case strings.HasSuffix(component, ".") || strings.HasSuffix(component, " "):
			return rejectEntry(name, "%q ends with a dot or space, which Windows cannot store", component)
		case strings.ContainsAny(component, `<>|?*"`):
			return rejectEntry(name, `contains one of the characters < > | ? * " that Windows does not allow`)
		}

		base := strings.ToUpper(strings.TrimRight(strings.SplitN(component, ".", 2)[0], " "))
		if windowsReserved[base] {
			return rejectEntry(name, "%q is a reserved Windows device name", component)
		}
	}
	return nil
}
