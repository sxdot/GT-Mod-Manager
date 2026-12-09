package installer

import (
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"
	"regexp"
	"strings"
)

// discGroupSlug is the slug of a renamed disc set: <set kind>-group-<name>. A renamed set is a group of its own: the
// app still removes it, and the next import from that disc starts a new set in the disc's own folder.
var discGroupSlug = regexp.MustCompile(`^gt[34]-disc-(cars|courses)-group-[a-z0-9-]+$`)

// discSetKind is a renamable disc set's kind (gt4-disc-cars, gt3-disc-cars or gt4-disc-courses), or "".
func discSetKind(slug string) string {
	if !discCarsSlug.MatchString(slug) && !discCoursesSlug.MatchString(slug) && !discGroupSlug.MatchString(slug) {
		return ""
	}
	for _, kind := range []string{"gt4-disc-courses", "gt3-disc-cars", "gt4-disc-cars"} {
		if strings.HasPrefix(slug, kind) {
			return kind
		}
	}
	return ""
}

// reservedFolder reports a name the app keeps for the sets it imports into.
func reservedFolder(name string) bool {
	lower := strings.ToLower(name)
	for _, base := range []string{"gt3_disc_cars", "gt4_disc_cars", "gt4_disc_courses"} {
		if lower == base || strings.HasPrefix(lower, base+"_") {
			return true
		}
	}
	return false
}

// rename gives an installed disc set's folder the player's name. Only the folder moves (one journaled move); its
// files are not read or rewritten, so the record's fingerprint stays valid.
func (m Manager) rename(db *ledger, opts Options) error {
	game, slug, _ := strings.Cut(opts.Key, "-")
	kind := discSetKind(slug)
	current, installed := db.Mods[opts.Key]
	if kind == "" || !installed {
		return fmt.Errorf("only installed disc car and course sets can be renamed")
	}
	if len(current.Current.Folders) != 1 {
		return fmt.Errorf("this set has no single folder to rename")
	}
	name := opts.Name
	if !folderPattern.MatchString(name) {
		return fmt.Errorf("a folder name uses letters, numbers, dots, dashes and underscores, and starts with a letter or number")
	}
	if reservedFolder(name) {
		return fmt.Errorf("names starting with gt3_disc_cars, gt4_disc_cars or gt4_disc_courses are kept for new imports")
	}
	old := current.Current.Folders[0].ID
	if name == old {
		return fmt.Errorf("the folder already has that name")
	}
	if info, err := m.fs.Lstat(filepath.Join(m.mods, old)); err != nil || !info.IsDir() {
		return fmt.Errorf("folder %s is missing from the mods folder", old)
	}
	if taken, err := m.existing(name); err != nil {
		return err
	} else if taken != "" {
		return fmt.Errorf("the mods folder already has a folder named %s", taken)
	}

	// The group's key comes from the new name, made unique among the installed mods.
	stem := strings.Trim(regexp.MustCompile(`[^a-z0-9]+`).ReplaceAllString(strings.ToLower(name), "-"), "-")
	if stem == "" {
		stem = "set"
	}
	prefix := game + "-" + kind + "-group-"
	if room := 85 - len(prefix) - 4; len(stem) > room {
		stem = strings.TrimRight(stem[:room], "-")
	}
	key := prefix + stem
	for n := 2; ; n++ {
		if other, taken := db.Mods[key]; !taken || other.Key == opts.Key {
			break
		}
		key = fmt.Sprintf("%s%s-%d", prefix, stem, n)
	}
	if !keyPattern.MatchString(key) {
		return fmt.Errorf("invalid folder name")
	}

	workRel, err := mkdirTemp(m.fs, m.state, "txn-")
	if err != nil {
		return err
	}
	defer m.fs.RemoveAll(workRel)
	txn := filepath.Base(workRel)
	j := journal{ID: txn, Moves: []relocation{{From: filepath.Join(m.mods, old), To: filepath.Join(m.mods, name)}}}
	// A rollback copy would bring back the old folder name: the renamed set starts without one.
	if current.Previous != nil {
		j.Retire = current.Previous.Backup
	}
	next := current.Current
	next.Folders = []folder{{ID: name, Hash: current.Current.Folders[0].Hash}}
	delete(db.Mods, opts.Key)
	db.Mods[key] = Installation{Key: key, Current: next}
	db.Last = txn
	if err := m.writeJSON("pending.json", j); err != nil {
		return err
	}
	applyErr := m.apply(&j)
	if applyErr == nil {
		applyErr = m.writeJSON("state.json", db)
	}
	var persisted ledger
	if applyErr == nil {
		persisted = *db
	} else if err := m.readJSON("state.json", &persisted); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return errors.Join(applyErr, err)
	}
	if err := m.recover(persisted.Last); err != nil {
		return errors.Join(applyErr, err)
	}
	return applyErr
}
