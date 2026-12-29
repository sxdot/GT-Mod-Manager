package installer

import (
	"archive/zip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"unicode"

	"gtmodmanager/server/internal/archive"
	"gtmodmanager/server/internal/pcsx2"
)

const MaxArchiveBytes = 8 << 30

type folder struct {
	ID   string `json:"id"`
	Hash string `json:"sha256"`
}

// stageArchive verifies the downloaded ZIP and unpacks its mod folders into <workRel>/incoming.
func stageArchive(ctx context.Context, opts Options, fsys FileSystem, workRel string) ([]folder, error) {
	work := fsys.Local(workRel)
	if work == "" && opts.Converter != "" && !bundledConverter(opts) {
		return nil, fmt.Errorf("conversions are not available on this device")
	}
	if work == "" && (opts.CarPort != "" || bundledConverter(opts)) {
		// The converter writes real files: the cars are converted in a local folder, then copied in.
		return stageLocally(opts, fsys, workRel, func(local *localFS) ([]folder, error) {
			return stageArchive(ctx, opts, local, ".")
		})
	}
	// The verified copy of the ZIP: in the transaction folder when it is a real one, else a temporary folder.
	copyDir := work
	if copyDir == "" {
		dir, err := os.MkdirTemp(opts.TempDir, "gtmm-archive-")
		if err != nil {
			return nil, err
		}
		defer os.RemoveAll(dir)
		copyDir = dir
	}
	archivePath := filepath.Join(copyDir, "archive.zip")
	defer os.Remove(archivePath)

	input, err := os.Open(opts.Archive)
	if err != nil {
		return nil, err
	}
	defer input.Close()
	info, err := input.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() < 1 || info.Size() > MaxArchiveBytes {
		return nil, fmt.Errorf("invalid ZIP file or size")
	}
	out, err := os.OpenFile(archivePath, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return nil, err
	}
	hash := sha256.New()
	n, copyErr := io.Copy(io.MultiWriter(out, hash), io.LimitReader(input, MaxArchiveBytes+1))
	closeErr := out.Close()
	if copyErr != nil || closeErr != nil || n != info.Size() || opts.SHA256 != hex.EncodeToString(hash.Sum(nil)) {
		return nil, fmt.Errorf("ZIP failed size or SHA-256 verification")
	}
	if _, err := archive.VerifyZIP(ctx, archivePath); err != nil {
		return nil, err
	}
	reader, err := zip.OpenReader(archivePath)
	if err != nil {
		return nil, err
	}
	defer reader.Close()
	if opts.Converter != "" {
		return importPCSX2(ctx, reader, opts, work)
	}

	var texturePack *pcsx2.Pack // one the game reads as it is
	if pack, err := pcsx2.Inspect(reader.File); err == nil && !slices.ContainsFunc(reader.File, func(entry *zip.File) bool {
		return strings.EqualFold(path.Base(entry.Name), "mod.ini")
	}) {
		if !readsReplacements(opts) {
			return nil, fmt.Errorf("this ZIP is a PCSX2 texture pack and needs conversion")
		}
		texturePack = &pack
	}

	game, slug := splitKey(opts.Key)
	files := make([]*zip.File, 0, len(reader.File))
	var candidates []string
	tops := make(map[string]bool)
	for _, entry := range reader.File {
		if entry.FileInfo().IsDir() || ignored(entry.Name) {
			continue
		}
		for _, component := range strings.Split(entry.Name, "/") {
			if len(component) > 255 {
				return nil, fmt.Errorf("ZIP path component is too long")
			}
		}
		files = append(files, entry)
		if top, _, ok := strings.Cut(entry.Name, "/"); ok {
			tops[top+"/"] = true
		}
		if strings.EqualFold(path.Base(entry.Name), "mod.ini") {
			prefix := strings.TrimSuffix(entry.Name, path.Base(entry.Name))
			if strings.Count(prefix, "/") <= 4 {
				candidates = append(candidates, prefix)
			}
		}
	}

	sort.Slice(candidates, func(i, j int) bool {
		if len(candidates[i]) == len(candidates[j]) {
			return candidates[i] < candidates[j]
		}
		return len(candidates[i]) < len(candidates[j])
	})
	var roots []string
	rootLookup := make(map[string]bool)
	for _, candidate := range candidates {
		if _, found := containingRoot(candidate, rootLookup); !found {
			roots = append(roots, candidate)
			rootLookup[candidate] = true
		}
	}
	if len(roots) == 0 && texturePack != nil {
		roots = []string{texturePack.Root}
	}
	if len(roots) == 0 {
		for _, entry := range files {
			if hasContentFolder(game, entry.Name) {
				roots = []string{""}
				break
			}
		}
		if len(roots) == 0 && len(tops) == 1 {
			for top := range tops {
				for _, entry := range files {
					if strings.HasPrefix(entry.Name, top) && hasContentFolder(game, strings.TrimPrefix(entry.Name, top)) {
						roots = []string{top}
						break
					}
				}
			}
		}
	}
	if len(roots) == 0 {
		return nil, fmt.Errorf("ZIP has no Revisited mod folder")
	}

	ids := make(map[string]bool)
	rootIDs := make(map[string]string)
	result := make([]folder, 0, len(roots))
	for _, prefix := range roots {
		id := folderID(slug)
		if prefix != "" {
			id = folderID(path.Base(strings.TrimSuffix(prefix, "/")))
		}
		if id == "" {
			id = "mod"
		}
		base := id
		for suffix := 2; ids[strings.ToLower(id)]; suffix++ {
			id = fmt.Sprintf("%s-%d", base, suffix)
		}
		ids[strings.ToLower(id)] = true
		rootIDs[prefix] = id
		result = append(result, folder{ID: id})
	}

	for _, entry := range files {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		prefix, found := containingRoot(entry.Name, rootIDs)
		if !found {
			continue
		}
		rel := strings.TrimPrefix(entry.Name, prefix)
		if texturePack != nil && strings.HasPrefix(rel, "dumps/") {
			continue // only a converter needs them
		}
		if strings.EqualFold(rel, "mod.ini") {
			if entry.UncompressedSize64 > 64<<10 {
				return nil, fmt.Errorf("mod.ini exceeds the upstream size limit")
			}
			rel = "mod.ini"
		}
		name := filepath.Join("incoming", rootIDs[prefix], filepath.FromSlash(rel))
		if err := extractEntry(fsys, filepath.Join(workRel, name), entry); err != nil {
			return nil, err
		}
	}
	if opts.CarPort != "" {
		if err := portCars(ctx, opts, work, result); err != nil {
			return nil, err
		}
	}
	incoming := filepath.Join(workRel, "incoming")
	for i := range result {
		digest, err := fingerprint(fsys, filepath.Join(incoming, result[i].ID))
		if err != nil {
			return nil, err
		}
		result[i].Hash = digest
		if err := syncTree(fsys, filepath.Join(incoming, result[i].ID)); err != nil {
			return nil, err
		}
	}
	if err := fsys.SyncDir(incoming); err != nil {
		return nil, err
	}
	return result, fsys.SyncDir(workRel)
}

func containingRoot[T any](name string, entries map[string]T) (string, bool) {
	if _, exists := entries[""]; exists {
		return "", true
	}
	for i := strings.IndexByte(name, '/'); i >= 0; {
		prefix := name[:i+1]
		if _, exists := entries[prefix]; exists {
			return prefix, true
		}
		next := strings.IndexByte(name[i+1:], '/')
		if next < 0 {
			break
		}
		i += next + 1
	}
	return "", false
}

func ignored(name string) bool {
	for _, component := range strings.Split(name, "/") {
		if strings.EqualFold(component, "__MACOSX") || strings.EqualFold(component, ".DS_Store") ||
			strings.EqualFold(component, "Thumbs.db") || strings.HasPrefix(component, "._") {
			return true
		}
	}
	return false
}

// splitKey is an installation's game and the mod's slug.
func splitKey(key string) (game, slug string) {
	if m := keyPattern.FindStringSubmatch(key); m != nil {
		return m[1], m[2]
	}
	return "", key
}

// readsReplacements: whether the game whose mods folder it is loads PCSX2 texture packs (replacements/) as they are.
// GT4 R-Spec (GT4 SpecII Revisited) and Tourist Trophy: R-Spec do; the others need them converted.
func readsReplacements(opts Options) bool {
	game, _ := splitKey(opts.Key)
	return game == "tt-rspec" || opts.Game == "specii"
}

// hasContentFolder: whether a ZIP entry is in a folder the game's mods have, so a ZIP without a mod.ini is a mod. A GT4
// Revisited mod may be one of GT4 R-Spec's own kinds (courses, HUDs). An empty game: any game's.
func hasContentFolder(game, name string) bool {
	top, _, ok := strings.Cut(name, "/")
	if !ok {
		return false
	}
	switch top {
	case "files", "makers", "events", "textures", "liveries", "wheels":
		return true
	case "cars":
		return game != "tt-rspec"
	case "bikes":
		return game == "tt-rspec" || game == ""
	case "courses", "huds", "replacements":
		return game != "gt3r"
	default:
		return false
	}
}

func folderID(name string) string {
	var result strings.Builder
	last := byte(0)
	for _, ch := range []byte(name) {
		if !((ch >= 'a' && ch <= 'z') || (ch >= 'A' && ch <= 'Z') || (ch >= '0' && ch <= '9') ||
			ch == '.' || ch == '_' || ch == '-') {
			ch = '_'
			if last == '_' {
				continue
			}
		}
		result.WriteByte(ch)
		last = ch
	}
	id := strings.TrimRight(strings.TrimLeft(result.String(), "._-"), "._")
	if len(id) > 48 {
		id = strings.TrimRight(id[:48], "._")
	}
	base, _, _ := strings.Cut(id, ".")
	base = strings.ToUpper(base)
	switch base {
	case "CON", "PRN", "AUX", "NUL":
		return id + "_mod"
	}
	if len(base) == 4 && (strings.HasPrefix(base, "COM") || strings.HasPrefix(base, "LPT")) &&
		base[3] >= '1' && base[3] <= '9' {
		return id + "_mod"
	}
	return id
}

func extractEntry(fsys FileSystem, name string, entry *zip.File) error {
	if err := mkdirAll(fsys, filepath.Dir(name)); err != nil {
		return err
	}
	dst, err := fsys.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL)
	if err != nil {
		return err
	}
	src, err := entry.Open()
	if err != nil {
		dst.Close()
		return err
	}
	n, copyErr := io.Copy(dst, src)
	src.Close()
	syncErr := dst.Sync()
	closeErr := dst.Close()
	if copyErr != nil || syncErr != nil || closeErr != nil || uint64(n) != entry.UncompressedSize64 {
		return fmt.Errorf("could not extract %q", entry.Name)
	}
	return nil
}

func fingerprint(fsys FileSystem, root string) (string, error) {
	h := sha256.New()
	err := walk(fsys, root, func(p string, d fs.DirEntry) error {
		rel, err := filepath.Rel(root, p)
		if err != nil {
			return err
		}
		if d.IsDir() {
			fmt.Fprintf(h, "d%s\x00", filepath.ToSlash(rel))
			return nil
		}
		if !d.Type().IsRegular() {
			return fmt.Errorf("unexpected file type in %s", p)
		}
		file, err := fsys.OpenFile(p, os.O_RDONLY)
		if err != nil {
			return err
		}
		sum := sha256.New()
		_, err = io.Copy(sum, file)
		file.Close()
		if err != nil {
			return err
		}
		fmt.Fprintf(h, "f%s\x00%x", filepath.ToSlash(rel), sum.Sum(nil))
		return nil
	})
	return hex.EncodeToString(h.Sum(nil)), err
}

func overlapKey(rel string) string {
	rel = strings.ToLower(filepath.ToSlash(rel))
	top, tail, ok := strings.Cut(rel, "/")
	if !ok {
		return ""
	}
	if top == "textures" && strings.HasSuffix(tail, ".png") {
		stem := strings.TrimSuffix(path.Base(tail), ".png")
		if len(stem) >= 16 {
			key := stem[len(stem)-16:]
			if _, err := hex.DecodeString(key); err == nil {
				return "textures/" + key
			}
		}
	}
	if !hasContentFolder("", rel) || strings.IndexFunc(rel, unicode.IsControl) >= 0 {
		return ""
	}
	return rel
}

func syncTree(fsys FileSystem, root string) error {
	var directories []string
	err := walk(fsys, root, func(p string, d fs.DirEntry) error {
		if d.IsDir() {
			directories = append(directories, p)
		}
		return nil
	})
	if err != nil {
		return err
	}
	for i := len(directories) - 1; i >= 0; i-- {
		if err := fsys.SyncDir(directories[i]); err != nil {
			return err
		}
	}
	return nil
}
