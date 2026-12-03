package archive

import (
	"encoding/binary"
	"os"
	"testing"
)

func TestPreflightValidZIP(t *testing.T) {
	filename := makeZIP(t, []string{
		"textures/car.png",
		"README.txt",
	})

	if err := PreflightZIP(filename); err != nil {
		t.Fatal(err)
	}
}

func TestPreflightOversizedDirectory(t *testing.T) {
	filename := makeZIP(t, []string{"test.txt"})

	data, err := os.ReadFile(filename)
	if err != nil {
		t.Fatal(err)
	}

	offset := len(data) - 22

	binary.LittleEndian.PutUint32(
		data[offset+12:],
		uint32(MaxCentralDirectoryBytes+1),
	)

	if err := os.WriteFile(filename, data, 0600); err != nil {
		t.Fatal(err)
	}

	if err := PreflightZIP(filename); err == nil {
		t.Fatal("oversized central directory accepted")
	}
}

func TestPreflightInvalidOffset(t *testing.T) {
	filename := makeZIP(t, []string{"test.txt"})

	data, err := os.ReadFile(filename)
	if err != nil {
		t.Fatal(err)
	}

	offset := len(data) - 22

	binary.LittleEndian.PutUint32(
		data[offset+16:], 0x7fffffff,
	)

	if err := os.WriteFile(filename, data, 0600); err != nil {
		t.Fatal(err)
	}

	if err := PreflightZIP(filename); err == nil {
		t.Fatal("invalid directory offset accepted")
	}
}

func TestPreflightIncorrectEntryCount(t *testing.T) {
	filename := makeZIP(t, []string{"test.txt"})

	data, err := os.ReadFile(filename)
	if err != nil {
		t.Fatal(err)
	}

	offset := len(data) - 22

	binary.LittleEndian.PutUint16(data[offset+8:], 2)
	binary.LittleEndian.PutUint16(data[offset+10:], 2)

	if err := os.WriteFile(filename, data, 0600); err != nil {
		t.Fatal(err)
	}

	if err := PreflightZIP(filename); err == nil {
		t.Fatal("incorrect entry count accepted")
	}
}

func TestPreflightTruncatedZIP(t *testing.T) {
	filename := makeZIP(t, []string{"test.txt"})

	stat, err := os.Stat(filename)
	if err != nil {
		t.Fatal(err)
	}

	if err := os.Truncate(filename, stat.Size()-10); err != nil {
		t.Fatal(err)
	}

	if err := PreflightZIP(filename); err == nil {
		t.Fatal("truncated archive accepted")
	}
}
