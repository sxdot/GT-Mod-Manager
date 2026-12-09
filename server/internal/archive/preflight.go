package archive

import (
	"bufio"
	"cmp"
	"context"
	"encoding/binary"
	"io"
	"os"
	"slices"
)

const (
	MaxCentralDirectoryBytes uint64 = 16 * 1024 * 1024
)

func PreflightZIP(filename string) error {
	return preflightZIP(context.Background(), filename)
}

func preflightZIP(ctx context.Context, filename string) error {
	file, err := os.Open(filename)
	if err != nil {
		return err
	}
	defer file.Close()

	stat, err := file.Stat()
	if err != nil {
		return err
	}

	size := stat.Size()

	if size < 22 {
		return invalid("archive is too small")
	}

	tailSize := int64(65 * 1024)

	if tailSize > size {
		tailSize = size
	}

	tail := make([]byte, int(tailSize))

	if _, err := file.ReadAt(tail, size-tailSize); err != nil {
		return err
	}

	for i := len(tail) - 22; i >= 0; i-- {
		if binary.LittleEndian.Uint32(tail[i:]) != 0x06054b50 {
			continue
		}

		commentLength := int(
			binary.LittleEndian.Uint16(tail[i+20:]),
		)

		// Reject ambiguous end records before the standard reader can
		// interpret a different central directory.
		if i+22+commentLength != len(tail) {
			return invalid("invalid ZIP end record comment length")
		}

		record := tail[i:]
		recordOffset := uint64(size - tailSize + int64(i))

		disk := binary.LittleEndian.Uint16(record[4:])
		cdDisk := binary.LittleEndian.Uint16(record[6:])
		diskEntries := binary.LittleEndian.Uint16(record[8:])
		totalEntries := binary.LittleEndian.Uint16(record[10:])

		if disk != 0 || cdDisk != 0 ||
			diskEntries != totalEntries {
			return invalid("multi-disk ZIP archives are unsupported")
		}

		entries := uint64(totalEntries)
		cdSize := uint64(binary.LittleEndian.Uint32(record[12:]))
		cdOffset := uint64(binary.LittleEndian.Uint32(record[16:]))

		directoryEnd := recordOffset

		var locator [20]byte
		hasLocator := false
		if recordOffset >= uint64(len(locator)) {
			if _, err := file.ReadAt(locator[:], int64(recordOffset)-int64(len(locator))); err != nil {
				return err
			}
			hasLocator = binary.LittleEndian.Uint32(locator[:]) == 0x07064b50
		}

		// Match the ZIP64 trigger used by archive/zip. The size sentinel
		// alone cannot be interpreted consistently by the standard reader.
		goUsesZIP64 := entries == 0xffff || cdSize == 0xffff || cdOffset == 0xffffffff
		if hasLocator && !goUsesZIP64 || cdSize == 0xffffffff && !goUsesZIP64 {
			return invalid("unsupported ZIP64 end record")
		}
		if !hasLocator && (cdSize == 0xffffffff || cdOffset == 0xffffffff) {
			return invalid("missing ZIP64 locator")
		}

		if hasLocator {
			if binary.LittleEndian.Uint32(locator[4:]) != 0 ||
				binary.LittleEndian.Uint32(locator[16:]) != 1 {
				return invalid("multi-disk ZIP64 is unsupported")
			}

			offset := binary.LittleEndian.Uint64(locator[8:])

			if offset > recordOffset-20 ||
				recordOffset-20-offset < 56 {
				return invalid("invalid ZIP64 record offset")
			}

			z64 := make([]byte, 56)

			if _, err := file.ReadAt(z64, int64(offset)); err != nil {
				return err
			}

			if binary.LittleEndian.Uint32(z64) != 0x06064b50 {
				return invalid("invalid ZIP64 record")
			}

			recordSize := binary.LittleEndian.Uint64(z64[4:])

			if recordSize < 44 ||
				recordSize != recordOffset-20-offset-12 {
				return invalid("invalid ZIP64 record size")
			}

			if binary.LittleEndian.Uint32(z64[16:]) != 0 ||
				binary.LittleEndian.Uint32(z64[20:]) != 0 {
				return invalid("multi-disk ZIP64 is unsupported")
			}

			zip64Entries := binary.LittleEndian.Uint64(z64[32:])

			if binary.LittleEndian.Uint64(z64[24:]) != zip64Entries {
				return invalid("inconsistent ZIP64 entry count")
			}

			zip64Size := binary.LittleEndian.Uint64(z64[40:])
			zip64Offset := binary.LittleEndian.Uint64(z64[48:])
			if entries != 0xffff && entries != zip64Entries ||
				cdSize != 0xffffffff && cdSize != zip64Size ||
				cdOffset != 0xffffffff && cdOffset != zip64Offset {
				return invalid("inconsistent ZIP64 directory fields")
			}
			entries, cdSize, cdOffset = zip64Entries, zip64Size, zip64Offset
			directoryEnd = offset
		}

		if entries == 0 || entries > MaxEntries {
			return invalid("invalid archive entry count")
		}

		if cdSize == 0 || cdSize > MaxCentralDirectoryBytes {
			return invalid("ZIP central directory exceeds limit")
		}

		if cdOffset > directoryEnd ||
			cdSize != directoryEnd-cdOffset {
			return invalid("invalid central directory boundaries")
		}

		section := io.NewSectionReader(
			file, int64(cdOffset), int64(cdSize),
		)

		var count uint64
		var consumed uint64

		header := make([]byte, 46)
		spans := make([]zipSpan, 0, entries)
		scratch := make([]byte, 2*65535)
		buffer := bufio.NewReader(section)

		for consumed < cdSize {
			if err := ctx.Err(); err != nil {
				return err
			}
			if cdSize-consumed < 46 {
				return invalid("truncated central directory")
			}

			if _, err := io.ReadFull(buffer, header); err != nil {
				return err
			}

			if binary.LittleEndian.Uint32(header) != 0x02014b50 {
				return invalid("invalid central directory entry")
			}

			if binary.LittleEndian.Uint16(header[34:]) != 0 {
				return invalid("multi-disk ZIP entry is unsupported")
			}

			nameLen := int(binary.LittleEndian.Uint16(header[28:]))
			extraLen := int(binary.LittleEndian.Uint16(header[30:]))
			commentLen := int(binary.LittleEndian.Uint16(header[32:]))
			variableLen := uint64(nameLen + extraLen + commentLen)
			consumed += 46
			if variableLen > cdSize-consumed {
				return invalid("invalid directory entry length")
			}
			fields := scratch[:nameLen+extraLen]
			if _, err := io.ReadFull(buffer, fields); err != nil {
				return err
			}
			if _, err := buffer.Discard(commentLen); err != nil {
				return err
			}
			span, err := checkLocalZIPEntry(file, cdOffset, header, fields[:nameLen], fields[nameLen:])
			if err != nil {
				return err
			}
			spans = append(spans, span)
			consumed += variableLen
			count++

			if count > MaxEntries || count > entries {
				return invalid("too many central directory entries")
			}
		}

		if count != entries {
			return invalid("inconsistent archive entry count")
		}

		slices.SortFunc(spans, func(a, b zipSpan) int {
			return cmp.Compare(a.start, b.start)
		})
		for i := 1; i < len(spans); i++ {
			if spans[i-1].end > spans[i].start {
				return invalid("overlapping ZIP entries")
			}
		}
		return nil
	}

	return invalid("ZIP end-of-directory record not found")
}
