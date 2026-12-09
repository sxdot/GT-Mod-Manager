package archive

import (
	"archive/zip"
	"context"
	"hash/crc32"
	"io"
	"path"
	"strings"
)

type contextReader struct {
	ctx    context.Context
	reader io.Reader
}

func (r contextReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}

	return r.reader.Read(p)
}

func VerifyZIP(ctx context.Context, filename string) (ZipInfo, error) {
	info, err := validateZIP(ctx, filename)
	if err != nil {
		return info, err
	}

	reader, err := zip.OpenReader(filename)
	if err != nil {
		return info, err
	}
	defer reader.Close()

	paths := make(map[string]bool)

	for _, entry := range reader.File {
		if err := ctx.Err(); err != nil {
			return info, err
		}
		name := strings.ToLower(path.Clean(entry.Name))
		paths[name] = entry.FileInfo().IsDir()
	}

	for name := range paths {
		if err := ctx.Err(); err != nil {
			return info, err
		}
		parent := path.Dir(name)

		for parent != "." {
			if directory, exists := paths[parent]; exists && !directory {
				return info, rejectEntry(parent, "is a file but other entries use it as a folder")
			}

			parent = path.Dir(parent)
		}
	}

	var expanded uint64

	buffer := make([]byte, 128*1024)

	for _, entry := range reader.File {
		if err := ctx.Err(); err != nil {
			return info, err
		}

		if entry.FileInfo().IsDir() {
			continue
		}

		file, err := entry.Open()
		if err != nil {
			return info, err
		}

		remaining := MaxExpandedBytes - expanded

		limit := entry.UncompressedSize64
		if limit > remaining {
			limit = remaining
		}

		source := contextReader{
			ctx:    ctx,
			reader: file,
		}

		checksum := crc32.NewIEEE()
		n, readErr := io.CopyBuffer(
			checksum,
			io.LimitReader(source, int64(limit)+1),
			buffer,
		)

		closeErr := file.Close()

		if readErr != nil {
			if ctxErr := ctx.Err(); ctxErr != nil {
				return info, ctxErr
			}
			return info, rejectEntry(entry.Name, "could not be unpacked: %v", readErr)
		}

		if closeErr != nil {
			return info, closeErr
		}

		if uint64(n) != entry.UncompressedSize64 ||
			uint64(n) > remaining {
			return info, rejectEntry(entry.Name, "unpacked size does not match the size recorded in the archive")
		}

		if checksum.Sum32() != entry.CRC32 {
			return info, rejectEntry(entry.Name, "checksum does not match; the archive is corrupt")
		}

		expanded += uint64(n)
	}

	return info, nil
}
