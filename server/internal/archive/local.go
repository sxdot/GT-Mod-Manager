package archive

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"io"
)

type zipSpan struct {
	start, end uint64
}

func checkLocalZIPEntry(file io.ReaderAt, directoryOffset uint64, header, name, extra []byte) (zipSpan, error) {
	var span zipSpan
	u32 := binary.LittleEndian.Uint32
	u16 := binary.LittleEndian.Uint16
	expanded, compressed, offset := u32(header[24:]), u32(header[20:]), u32(header[42:])
	var values = []uint64{uint64(expanded), uint64(compressed), uint64(offset)}
	if err := resolveZIP64(values, extra); err != nil {
		return span, err
	}
	span.start = values[2]
	if span.start > directoryOffset || directoryOffset-span.start < 30 {
		return span, fmt.Errorf("invalid ZIP local header offset")
	}

	var local [30]byte
	if _, err := file.ReadAt(local[:], int64(span.start)); err != nil {
		return span, err
	}
	flags := u16(header[8:])
	if u32(local[:]) != 0x04034b50 || flags != u16(local[6:]) || u16(header[10:]) != u16(local[8:]) {
		return span, fmt.Errorf("ZIP local header disagrees with central directory")
	}
	nameLen, extraLen := int(u16(local[26:])), int(u16(local[28:]))
	start := span.start + 30 + uint64(nameLen+extraLen)
	if nameLen != len(name) || nameLen > 1024 || start > directoryOffset || values[1] > directoryOffset-start {
		return span, fmt.Errorf("invalid ZIP local entry boundaries")
	}
	var localName [1024]byte
	if _, err := file.ReadAt(localName[:nameLen], int64(span.start+30)); err != nil {
		return span, err
	}
	if !bytes.Equal(localName[:nameLen], name) {
		return span, fmt.Errorf("ZIP local filename disagrees with central directory")
	}

	span.end = start + values[1]
	if flags&8 != 0 {
		// The descriptor has an optional signature and either 32-bit
		// or 64-bit sizes. Check both forms against the directory.
		var descriptor [24]byte
		length := min(uint64(len(descriptor)), directoryOffset-span.end)
		if _, err := file.ReadAt(descriptor[:length], int64(span.end)); err != nil {
			return span, err
		}
		n := descriptorLength(descriptor[:length], u32(header[16:]), values[1], values[0],
			u32(local[18:]) == 0xffffffff || u32(local[22:]) == 0xffffffff)
		if n == 0 {
			return span, fmt.Errorf("invalid ZIP data descriptor")
		}
		span.end += uint64(n)
	} else {
		sizes := []uint64{uint64(u32(local[22:])), uint64(u32(local[18:]))}
		if sizes[0] == 0xffffffff || sizes[1] == 0xffffffff {
			extra := make([]byte, extraLen)
			if _, err := file.ReadAt(extra, int64(span.start+30+uint64(nameLen))); err != nil {
				return span, err
			}
			if err := resolveZIP64(sizes, extra); err != nil {
				return span, err
			}
		}
		if u32(local[14:]) != u32(header[16:]) || sizes[0] != values[0] || sizes[1] != values[1] {
			return span, fmt.Errorf("ZIP local sizes or checksum disagree with central directory")
		}
	}
	if len(name) > 0 && name[len(name)-1] == '/' && (values[0] != 0 || values[1] > maxEmptyDirectoryStream || u32(header[16:]) != 0) {
		return span, fmt.Errorf("ZIP directory contains file data")
	}
	return span, nil
}

// Some zip tools store folder entries as an empty deflate stream (2 bytes) rather than
// with no data at all. The entry still holds no file content: its uncompressed size and
// CRC are zero, so a few bytes of compressed data is allowed.
const maxEmptyDirectoryStream = 16

func resolveZIP64(values []uint64, extra []byte) error {
	needsExtra := false
	for _, value := range values {
		needsExtra = needsExtra || value == 0xffffffff
	}
	if !needsExtra {
		return nil
	}

	for len(extra) >= 4 {
		tag := binary.LittleEndian.Uint16(extra)
		size := int(binary.LittleEndian.Uint16(extra[2:]))
		extra = extra[4:]
		if size > len(extra) {
			break
		}
		if tag == 1 {
			field := extra[:size]
			for i, value := range values {
				if value == 0xffffffff {
					if len(field) < 8 {
						return fmt.Errorf("truncated ZIP64 entry field")
					}
					values[i] = binary.LittleEndian.Uint64(field)
					field = field[8:]
				}
			}
			return nil
		}
		extra = extra[size:]
	}
	return fmt.Errorf("missing ZIP64 entry field")
}

func descriptorLength(data []byte, crc uint32, compressed, expanded uint64, wide bool) int {
	u32 := binary.LittleEndian.Uint32
	u64 := binary.LittleEndian.Uint64
	start := 0
	if len(data) >= 4 && u32(data) == 0x08074b50 {
		start = 4
	}
	if data = data[start:]; len(data) < 12 || u32(data) != crc {
		return 0
	}
	if !wide && compressed < 0xffffffff && expanded < 0xffffffff &&
		uint64(u32(data[4:])) == compressed && uint64(u32(data[8:])) == expanded {
		return start + 12
	}
	if len(data) >= 20 && u64(data[4:]) == compressed && u64(data[12:]) == expanded {
		return start + 20
	}
	return 0
}
