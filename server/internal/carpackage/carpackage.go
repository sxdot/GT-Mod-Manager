// Package carpackage makes the "car packages" of GT4 Revisited's online races out of mod archives: one mod car's file and the
// pictures and bodies it names, in the game's own layout (the shared engine's game/mod_package.h, GT4R's
// net/mod_car_package.h). The game names a package by the SHA-256 of these bytes, so they are made exactly as it makes them.
package carpackage

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"path"
	"slices"
	"strings"
)

const (
	MaxBytes = 32 << 20 // the game's limits
	maxFiles = 8
	maxINI   = 64 << 10
	maxGLB   = 16 << 20
	maxPNG   = 4 << 20
)

type part struct {
	path string
	file *zip.File
}

// Package is one car of an archive: its bytes are read from the archive as they are written out.
type Package struct {
	Label string
	Size  int64
	parts []part
}

// Find gives the packages of an archive's GT4 Revisited cars. A car the game sends to nobody (exported from a disc) or that
// lacks one of its files is left out.
func Find(archive *zip.Reader) []*Package {
	files := make(map[string]*zip.File, len(archive.File))
	for _, f := range archive.File {
		files[f.Name] = f
	}
	var out []*Package
	for _, f := range archive.File {
		dir, name := path.Split(f.Name)
		if !strings.EqualFold(path.Ext(name), ".ini") || f.UncompressedSize64 > maxINI || (dir != "cars/" && !strings.HasSuffix(dir, "/cars/")) {
			continue
		}
		if p := car(files, f, strings.TrimSuffix(dir, "cars/")); p != nil {
			out = append(out, p)
		}
	}
	return out
}

func car(files map[string]*zip.File, ini *zip.File, root string) *Package {
	var text bytes.Buffer
	if copyFile(&text, ini) != nil {
		return nil
	}
	label, named, exported := read(text.String())
	if label == "" || len(label) >= 0x40 || exported {
		return nil
	}
	p := &Package{Label: label, parts: []part{{"cars/" + label + ".ini", ini}}}
	if !safePath(p.parts[0].path) {
		return nil
	}
	for _, name := range named {
		f := files[root+name]
		if f == nil || !safePath(name) {
			return nil
		}
		limit := uint64(maxPNG)
		switch strings.ToLower(path.Ext(name)) {
		case ".glb":
			limit = maxGLB
		case ".png":
		default:
			return nil
		}
		if f.UncompressedSize64 > limit {
			return nil
		}
		p.parts = append(p.parts, part{name, f})
	}
	if len(p.parts) > maxFiles {
		return nil
	}
	// The car's file first, then by path.
	slices.SortFunc(p.parts[1:], func(a, b part) int { return strings.Compare(a.path, b.path) })
	p.Size = int64(len(p.head()))
	for _, f := range p.parts {
		p.Size += int64(1+len(f.path)+4) + int64(f.file.UncompressedSize64)
	}
	if p.Size > MaxBytes {
		return nil
	}
	return p
}

func (p *Package) head() []byte {
	b := append([]byte("GT3PKG1\x00"), byte(len(p.Label)))
	return append(append(b, p.Label...), byte(len(p.parts)))
}

// Write writes the package's bytes.
func (p *Package) Write(w io.Writer) error {
	if _, err := w.Write(p.head()); err != nil {
		return err
	}
	for _, f := range p.parts {
		b := append([]byte{byte(len(f.path))}, f.path...)
		b = binary.LittleEndian.AppendUint32(b, uint32(f.file.UncompressedSize64))
		if _, err := w.Write(b); err != nil {
			return err
		}
		if err := copyFile(w, f.file); err != nil {
			return err
		}
	}
	return nil
}

// SHA256 is the package's name.
func (p *Package) SHA256() (string, error) {
	h := sha256.New()
	if err := p.Write(h); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func copyFile(w io.Writer, f *zip.File) error {
	r, err := f.Open()
	if err != nil {
		return err
	}
	defer r.Close()
	size := int64(f.UncompressedSize64)
	n, err := io.Copy(w, io.LimitReader(r, size+1))
	if err == nil && n != size {
		err = errors.New("size differs")
	}
	if err != nil {
		return fmt.Errorf("%s: %w", f.Name, err)
	}
	return nil
}

// read takes from a car file what its package needs, by the game's rules (formats/db/mod_cars.cpp, parse_mod_car): the label,
// the files it names, and whether it was exported from a disc.
func read(text string) (label string, named []string, exported bool) {
	trim := func(s string) string { return strings.Trim(s, " \t\r\n\v\f") }
	// Where each file is named; the last value of a key counts.
	keys := []string{"dealer.thumb", "dealer.picture", "dealer.logo", "model.file", "model.menu", "model.race", "model.day", "model.eve", "model.night"}
	values := map[string]string{}
	section := ""
	for line := range strings.SplitSeq(text, "\n") {
		line = trim(line)
		if line == "" || line[0] == '#' || line[0] == ';' {
			continue
		}
		if line[0] == '[' {
			if end := strings.IndexByte(line, ']'); end >= 0 {
				if rest := trim(line[end+1:]); rest == "" || rest[0] == ';' || rest[0] == '#' {
					section = strings.ToLower(trim(line[1:end]))
					continue
				}
			}
		}
		key, value, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		value = trim(value)
		for i := 1; i < len(value); i++ { // a comment after a space
			if (value[i] == ';' || value[i] == '#') && (value[i-1] == ' ' || value[i-1] == '\t') {
				value = trim(value[:i])
				break
			}
		}
		values[section+"."+strings.ToLower(trim(key))] = value
	}
	for _, key := range keys {
		if v := values[key]; v != "" && !slices.Contains(named, v) {
			named = append(named, v)
		}
	}
	return values["car.label"], named, values["car.records"] != ""
}

// safePath is the engine's safe_package_path.
func safePath(p string) bool {
	if p == "" || len(p) > 96 {
		return false
	}
	parts := strings.Split(p, "/")
	if len(parts) > 3 {
		return false
	}
	for _, s := range parts {
		if s == "" || s[0] == '.' || len(s) > 48 {
			return false
		}
		for _, c := range []byte(s) {
			if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c == '.' || c == '_' || c == '-') {
				return false
			}
		}
	}
	return true
}
