// Package modfolders describes the folders GT4 R-Spec makes of a mod archive (the shared engine's vfs/mod_archive.cpp), so that the
// game can tell which mods of the site a player already has, however they were installed. The rules and the print are the
// game's own (src/gt4r/store/match.cpp): both have a test with the same folder and the same print.
package modfolders

import (
	"archive/zip"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"slices"
	"strconv"
	"strings"
)

// Folder is one mod folder. ID is its name in the mods folder, "" where that comes from the archive's own name.
type Folder struct {
	ID      string   `json:"id,omitempty"`
	Name    string   `json:"name,omitempty"`    // mod.ini's
	Version string   `json:"version,omitempty"` // mod.ini's
	Print   string   `json:"print,omitempty"`
	Cars    []string `json:"cars,omitempty"` // the labels of its cars/*.ini, in lower case, sorted
}

const (
	maxDepth   = 4
	maxINI     = 64 << 10
	maxFolders = 400
	maxCars    = 400
)

type entry struct {
	name string
	file *zip.File
}

// Find gives an archive's mod folders; none when the game could not install it.
func Find(archive *zip.Reader) []Folder {
	var files []entry
	for _, f := range archive.File {
		name := cleaned(f.Name)
		if name == "" || strings.HasSuffix(f.Name, "/") || strings.HasSuffix(f.Name, `\`) || !f.Mode().IsRegular() || ignored(name) {
			continue
		}
		files = append(files, entry{name, f})
	}
	roots, packs := roots(files)
	var out []Folder
	for _, root := range roots {
		if len(out) == maxFolders {
			break
		}
		folder := Folder{ID: folderID(strings.TrimSuffix(root, "/"))}
		var lines []string
		for _, e := range files {
			rel, ok := strings.CutPrefix(e.name, root)
			if !ok || rel == "" || packs && !strings.HasPrefix(rel, "replacements/") {
				continue
			}
			lower := strings.ToLower(rel)
			if lower == "mod.ini" {
				ini := readINI(e.file)
				folder.Name, folder.Version = ini["mod.name"], ini["mod.version"]
				continue // (the game writes the player's order of the mods in it)
			}
			if hidden(rel) {
				continue
			}
			lines = append(lines, rel+"\t"+strconv.FormatUint(e.file.UncompressedSize64, 10)+"\n")
			if in, ok := strings.CutPrefix(lower, "cars/"); ok && !strings.Contains(in, "/") && strings.HasSuffix(in, ".ini") && len(folder.Cars) < maxCars {
				if label := strings.ToLower(readINI(e.file)["car.label"]); label != "" && !slices.Contains(folder.Cars, label) {
					folder.Cars = append(folder.Cars, label)
				}
			}
		}
		slices.Sort(folder.Cars)
		folder.Print = printOf(lines)
		out = append(out, folder)
	}
	return out
}

// printOf names a folder's content by its files' paths and sizes. ("" for one without files.)
func printOf(lines []string) string {
	if len(lines) == 0 {
		return ""
	}
	slices.Sort(lines)
	sum := sha256.Sum256([]byte(strings.Join(lines, "")))
	return hex.EncodeToString(sum[:16])
}

// roots gives the prefixes of the mods; packs when only their replacements/ is installed.
func roots(files []entry) (out []string, packs bool) {
	var found []string
	for _, e := range files {
		at := strings.LastIndexByte(e.name, '/') + 1
		if strings.EqualFold(e.name[at:], "mod.ini") && strings.Count(e.name[:at], "/") <= maxDepth {
			found = append(found, e.name[:at])
		}
	}
	slices.SortFunc(found, func(a, b string) int {
		if len(a) != len(b) {
			return len(a) - len(b)
		}
		return strings.Compare(a, b)
	})
	for _, dir := range found {
		if !slices.ContainsFunc(out, func(r string) bool { return strings.HasPrefix(dir, r) }) {
			out = append(out, dir)
		}
	}
	if len(out) > 0 {
		return out, false
	}
	var tops []string
	for _, e := range files {
		if top, _, ok := strings.Cut(e.name, "/"); ok && !slices.Contains(tops, top+"/") {
			tops = append(tops, top+"/")
		}
	}
	pcsx2 := func(prefix string) (dirs []string) {
		add := func(in string) {
			for _, e := range files {
				rest, ok := strings.CutPrefix(e.name, in)
				if !ok {
					continue
				}
				serial, rest, ok := strings.Cut(rest, "/")
				if ok && serial != "" && strings.HasPrefix(rest, "replacements/") && !slices.Contains(dirs, in+serial+"/") {
					dirs = append(dirs, in+serial+"/")
				}
			}
		}
		add(prefix + "textures/")
		if prefix != "" {
			add(prefix)
		}
		slices.Sort(dirs)
		return dirs
	}
	if out = pcsx2(""); len(out) == 0 && len(tops) == 1 {
		out = pcsx2(tops[0])
	}
	if len(out) > 0 {
		return out, true
	}
	isMod := func(prefix string) bool {
		return slices.ContainsFunc(files, func(e entry) bool {
			rest, ok := strings.CutPrefix(e.name, prefix)
			dir, _, sub := strings.Cut(rest, "/")
			return ok && sub && slices.Contains([]string{"files", "cars", "makers", "courses", "events", "textures", "liveries", "wheels", "shaders", "huds", "replacements"}, dir)
		})
	}
	if isMod("") {
		return []string{""}, false
	}
	if len(tops) == 1 && isMod(tops[0]) {
		return tops, false
	}
	return nil, false
}

func cleaned(name string) string {
	parts := strings.Split(strings.ReplaceAll(name, `\`, "/"), "/")
	parts = slices.DeleteFunc(parts, func(p string) bool { return p == "" || p == "." })
	return strings.Join(parts, "/")
}

func ignored(name string) bool {
	base := name[strings.LastIndexByte(name, '/')+1:]
	return strings.HasPrefix(name, "__MACOSX/") || base == ".DS_Store" || strings.HasPrefix(base, "._") || base == "Thumbs.db" || base == "desktop.ini"
}

// hidden files are left out of the print: file managers and the game's store add some.
func hidden(rel string) bool { return strings.HasPrefix(rel, ".") || strings.Contains(rel, "/.") }

// folderID is the engine's mod_id_from, of the last part of a path.
func folderID(path string) string {
	var out []byte
	for _, c := range []byte(path[strings.LastIndexByte(path, '/')+1:]) {
		ok := c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '.' || c == '_' || c == '-'
		if !ok {
			if len(out) > 0 && out[len(out)-1] == '_' {
				continue
			}
			c = '_'
		}
		out = append(out, c)
	}
	trim := func(s string) string { return strings.TrimRight(strings.TrimLeft(s, "._-"), "._") }
	id := trim(string(out))
	if len(id) > 48 {
		id = trim(id[:48])
	}
	return id
}

// readINI gives "section.key" (lower case) to value; the last of a key counts. Nothing for a file that is too large or damaged.
func readINI(f *zip.File) map[string]string {
	values := map[string]string{}
	if f.UncompressedSize64 > maxINI {
		return values
	}
	r, err := f.Open()
	if err != nil {
		return values
	}
	defer r.Close()
	text, err := io.ReadAll(io.LimitReader(r, maxINI))
	if err != nil {
		return values
	}
	section := ""
	for line := range strings.SplitSeq(strings.TrimPrefix(string(text), "\ufeff"), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || line[0] == '#' || line[0] == ';' {
			continue
		}
		if line[0] == '[' {
			if end := strings.IndexByte(line, ']'); end >= 0 {
				section = strings.ToLower(strings.TrimSpace(line[1:end]))
				continue
			}
		}
		key, value, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		value = strings.TrimSpace(value)
		for i := 1; i < len(value); i++ { // a comment after a space
			if (value[i] == ';' || value[i] == '#') && (value[i-1] == ' ' || value[i-1] == '\t') {
				value = strings.TrimSpace(value[:i])
				break
			}
		}
		values[section+"."+strings.ToLower(strings.TrimSpace(key))] = strings.ToValidUTF8(value, "?")
	}
	return values
}
