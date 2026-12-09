package archive

import (
	"archive/zip"
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// normalizedName fixes the path spellings some ZIP tools write that mean the
// same thing as the standard form: Windows PowerShell's Compress-Archive
// separates folders with "\", and some tools prefix every entry with "./".
// Nothing is removed that could change where a file lands: "..", drive
// letters and absolute paths survive as "../", "C:/" and "/", which the
// validator still rejects.
func normalizedName(name string) string {
	name = strings.ReplaceAll(name, "\\", "/")
	for strings.HasPrefix(name, "./") {
		name = name[2:]
	}
	return name
}

// NormalizeZIP rewrites the archive at filename in place when some entry
// names use a non-standard spelling (see normalizedName). Compressed data is
// copied unchanged. It reports whether the file was rewritten. The archive
// must still pass VerifyZIP afterwards.
func NormalizeZIP(ctx context.Context, filename string) (bool, error) {
	if err := preflightZIP(ctx, filename); err != nil {
		return false, err
	}

	reader, err := zip.OpenReader(filename)
	if err != nil {
		return false, invalid("not a valid ZIP archive: " + err.Error())
	}
	defer reader.Close()

	changed := false
	for _, entry := range reader.File {
		if normalizedName(entry.Name) != entry.Name {
			changed = true
			break
		}
	}
	if !changed {
		return false, nil
	}

	out, err := os.CreateTemp(filepath.Dir(filename), ".normalize-*.zip")
	if err != nil {
		return false, err
	}
	outPath := out.Name()
	defer os.Remove(outPath)
	defer out.Close()

	writer := zip.NewWriter(out)
	for _, entry := range reader.File {
		if err := ctx.Err(); err != nil {
			return false, err
		}

		header := entry.FileHeader
		header.Name = normalizedName(entry.Name)
		// The extra fields may hold the old name (Info-ZIP Unicode path)
		// or ZIP64 sizes the writer adds again itself.
		header.Extra = nil
		header.Comment = ""
		// Old Compress-Archive marks folder entries only by the
		// trailing "\", so the directory bit must follow the new name.
		if strings.HasSuffix(header.Name, "/") {
			header.CompressedSize64, header.UncompressedSize64, header.CRC32 = 0, 0, 0
			if _, err := writer.CreateHeader(&header); err != nil {
				return false, err
			}
			continue
		}

		raw, err := entry.OpenRaw()
		if err != nil {
			return false, err
		}
		target, err := writer.CreateRaw(&header)
		if err != nil {
			return false, err
		}
		if _, err := io.Copy(target, contextReader{ctx: ctx, reader: raw}); err != nil {
			return false, err
		}
	}
	if err := writer.Close(); err != nil {
		return false, err
	}
	if err := out.Sync(); err != nil {
		return false, err
	}
	if err := out.Close(); err != nil {
		return false, err
	}
	if err := os.Rename(outPath, filename); err != nil {
		return false, err
	}
	return true, nil
}
