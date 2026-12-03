package archive

import (
	"archive/zip"
	"context"
	"fmt"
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
				return info, fmt.Errorf(
					"file used as parent directory: %s", parent,
				)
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
			return info, fmt.Errorf(
				"archive verification failed for %s: %w",
				entry.Name, readErr,
			)
		}

		if closeErr != nil {
			return info, closeErr
		}

		if uint64(n) != entry.UncompressedSize64 ||
			uint64(n) > remaining {
			return info, fmt.Errorf(
				"invalid expanded size for %s", entry.Name,
			)
		}

		if checksum.Sum32() != entry.CRC32 {
			return info, fmt.Errorf("invalid checksum for %s", entry.Name)
		}

		expanded += uint64(n)
	}

	return info, nil
}
