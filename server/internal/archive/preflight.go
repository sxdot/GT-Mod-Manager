package archive

import (
	"encoding/binary"
	"fmt"
	"io"
	"os"
)

const (
	MaxCentralDirectoryBytes uint64 = 16 * 1024 * 1024
)

func PreflightZIP(filename string) error {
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
		return fmt.Errorf("archive is too small")
	}

	tailSize := int64(65535 + 22)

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

		if i+22+commentLength != len(tail) {
			continue
		}

		record := tail[i:]
		recordOffset := uint64(size - tailSize + int64(i))

		disk := binary.LittleEndian.Uint16(record[4:])
		cdDisk := binary.LittleEndian.Uint16(record[6:])
		diskEntries := binary.LittleEndian.Uint16(record[8:])
		totalEntries := binary.LittleEndian.Uint16(record[10:])

		if disk != 0 || cdDisk != 0 ||
			diskEntries != totalEntries {
			return fmt.Errorf("multi-disk ZIP archives are unsupported")
		}

		entries := uint64(totalEntries)
		cdSize := uint64(binary.LittleEndian.Uint32(record[12:]))
		cdOffset := uint64(binary.LittleEndian.Uint32(record[16:]))

		directoryEnd := recordOffset

		if entries == 0xffff ||
			cdSize == 0xffffffff ||
			cdOffset == 0xffffffff {

			if recordOffset < 20 {
				return fmt.Errorf("missing ZIP64 locator")
			}

			locator := make([]byte, 20)

			if _, err := file.ReadAt(
				locator, int64(recordOffset-20),
			); err != nil {
				return err
			}

			if binary.LittleEndian.Uint32(locator) != 0x07064b50 {
				return fmt.Errorf("invalid ZIP64 locator")
			}

			if binary.LittleEndian.Uint32(locator[4:]) != 0 ||
				binary.LittleEndian.Uint32(locator[16:]) != 1 {
				return fmt.Errorf("multi-disk ZIP64 is unsupported")
			}

			offset := binary.LittleEndian.Uint64(locator[8:])

			if offset > recordOffset-20 ||
				recordOffset-20-offset < 56 {
				return fmt.Errorf("invalid ZIP64 record offset")
			}

			z64 := make([]byte, 56)

			if _, err := file.ReadAt(z64, int64(offset)); err != nil {
				return err
			}

			if binary.LittleEndian.Uint32(z64) != 0x06064b50 {
				return fmt.Errorf("invalid ZIP64 record")
			}

			recordSize := binary.LittleEndian.Uint64(z64[4:])

			if recordSize < 44 ||
				recordSize != recordOffset-20-offset-12 {
				return fmt.Errorf("invalid ZIP64 record size")
			}

			if binary.LittleEndian.Uint32(z64[16:]) != 0 ||
				binary.LittleEndian.Uint32(z64[20:]) != 0 {
				return fmt.Errorf("multi-disk ZIP64 is unsupported")
			}

			entries = binary.LittleEndian.Uint64(z64[32:])

			if binary.LittleEndian.Uint64(z64[24:]) != entries {
				return fmt.Errorf("inconsistent ZIP64 entry count")
			}

			cdSize = binary.LittleEndian.Uint64(z64[40:])
			cdOffset = binary.LittleEndian.Uint64(z64[48:])
			directoryEnd = offset
		}

		if entries == 0 || entries > MaxEntries {
			return fmt.Errorf("invalid archive entry count")
		}

		if cdSize == 0 || cdSize > MaxCentralDirectoryBytes {
			return fmt.Errorf("ZIP central directory exceeds limit")
		}

		if cdOffset > directoryEnd ||
			cdSize != directoryEnd-cdOffset {
			return fmt.Errorf("invalid central directory boundaries")
		}

		section := io.NewSectionReader(
			file, int64(cdOffset), int64(cdSize),
		)

		var count uint64
		var consumed uint64

		header := make([]byte, 46)

		for consumed < cdSize {
			if cdSize-consumed < 46 {
				return fmt.Errorf("truncated central directory")
			}

			if _, err := io.ReadFull(section, header); err != nil {
				return err
			}

			if binary.LittleEndian.Uint32(header) != 0x02014b50 {
				return fmt.Errorf("invalid central directory entry")
			}

			extra := uint64(binary.LittleEndian.Uint16(header[28:])) +
				uint64(binary.LittleEndian.Uint16(header[30:])) +
				uint64(binary.LittleEndian.Uint16(header[32:]))

			consumed += 46

			if extra > cdSize-consumed {
				return fmt.Errorf("invalid directory entry length")
			}

			if _, err := section.Seek(int64(extra), io.SeekCurrent); err != nil {
				return err
			}

			consumed += extra
			count++

			if count > MaxEntries || count > entries {
				return fmt.Errorf("too many central directory entries")
			}
		}

		if count != entries {
			return fmt.Errorf("inconsistent archive entry count")
		}

		return nil
	}

	return fmt.Errorf("ZIP end-of-directory record not found")
}
