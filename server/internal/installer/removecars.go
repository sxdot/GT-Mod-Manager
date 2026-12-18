package installer

import (
	"context"
	"fmt"
	"path/filepath"
	"regexp"
	"strings"
)

// carStem is a car file's name in a disc set's cars/ folder, without .ini.
var carStem = regexp.MustCompile(`^[a-z0-9_]{1,80}$`)

// carOwner is the car among stems whose file `name` is: a file named after a car (models/<stem>.glb,
// <stem>_day.glb, images/<stem>_thumb.png, g3_<stem>_menu.glb …), by the longest stem it starts with. Empty: shared.
func carOwner(name string, stems map[string]bool) string {
	base, _, _ := strings.Cut(strings.ToLower(name), ".")
	owner := ""
	for stem := range stems {
		if len(stem) <= len(owner) {
			continue
		}
		for _, prefix := range []string{"", "g3_", "g4_"} {
			s := prefix + stem
			if base == s || strings.HasPrefix(base, s+"_") {
				owner = stem
				break
			}
		}
	}
	return owner
}

// stageRemoveCars copies the installed disc set's folders into incoming without the chosen cars' files. The set as it
// was becomes the rollback copy, so Rollback brings the cars back.
func (m Manager) stageRemoveCars(ctx context.Context, opts Options, current Release, incoming string) ([]folder, error) {
	if _, slug, _ := strings.Cut(opts.Key, "-"); !discCarsSlug.MatchString(slug) {
		return nil, fmt.Errorf("cars can be removed only from a set of disc cars")
	}
	chosen := make(map[string]bool)
	for _, stem := range opts.Cars {
		if !carStem.MatchString(stem) {
			return nil, fmt.Errorf("invalid car %q", stem)
		}
		chosen[stem] = true
	}
	if len(chosen) == 0 {
		return nil, fmt.Errorf("choose the cars to remove")
	}
	if err := m.fs.Mkdir(incoming); err != nil {
		return nil, err
	}
	removed := 0
	folders := make([]folder, 0, len(current.Folders))
	for _, dir := range current.Folders {
		source := filepath.Join(m.mods, dir.ID)
		stems := make(map[string]bool)
		if entries, err := m.fs.ReadDir(filepath.Join(source, "cars")); err == nil {
			for _, entry := range entries {
				if stem, ok := strings.CutSuffix(strings.ToLower(entry.Name()), ".ini"); ok && !entry.IsDir() {
					stems[stem] = true
				}
			}
		}
		destination := filepath.Join(incoming, dir.ID)
		if err := m.fs.Mkdir(destination); err != nil {
			return nil, err
		}
		n, err := copyWithoutCars(ctx, m.fs, source, destination, stems, chosen, true)
		if err != nil {
			return nil, err
		}
		removed += n
		hash, err := fingerprint(m.fs, destination)
		if err != nil {
			return nil, err
		}
		if err := syncTree(m.fs, destination); err != nil {
			return nil, err
		}
		folders = append(folders, folder{ID: dir.ID, Hash: hash})
	}
	if removed == 0 {
		return nil, fmt.Errorf("none of the chosen cars is in this set")
	}
	return folders, nil
}

// copyWithoutCars copies source into destination, leaving out the files of the chosen cars; it returns how many it left out.
func copyWithoutCars(ctx context.Context, fsys FileSystem, source, destination string, stems, chosen map[string]bool, top bool) (int, error) {
	entries, err := fsys.ReadDir(source)
	if err != nil {
		return 0, err
	}
	removed := 0
	for _, entry := range entries {
		if err := ctx.Err(); err != nil {
			return 0, err
		}
		from, to := filepath.Join(source, entry.Name()), filepath.Join(destination, entry.Name())
		info, err := fsys.Lstat(from)
		if err != nil {
			return 0, err
		}
		if info.IsDir() && !top && chosen[carOwner(entry.Name(), stems)] {
			removed++ // a folder of the car's own (files/<stem>/)
			continue
		}
		if info.IsDir() {
			if err := fsys.Mkdir(to); err != nil {
				return 0, err
			}
			n, err := copyWithoutCars(ctx, fsys, from, to, stems, chosen, false)
			if err != nil {
				return 0, err
			}
			removed += n
			continue
		}
		if !info.Mode().IsRegular() {
			return 0, fmt.Errorf("unsupported disc car file: %s", from)
		}
		if !top && chosen[carOwner(entry.Name(), stems)] {
			removed++
			continue
		}
		if err := preserveDiscFile(fsys, from, to); err != nil {
			return 0, err
		}
	}
	return removed, nil
}
