package installer

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// carFilePattern is a car file inside a mod, with forward slashes.
var carFilePattern = regexp.MustCompile(`^cars/[^/\\\x00-\x1f]+\.[iI][nN][iI]$`)

const maxCarFile = 4 << 20

// edit replaces a car file of any mod in the mods folder. A mod the app installed keeps working with it: its record
// takes the folder's new fingerprint, so the mod still updates, rolls back and uninstalls. A folder that had already
// changed outside the app keeps its old record, as that change was not the app's.
func (m Manager) edit(db *ledger, opts Options) error {
	if !carFilePattern.MatchString(opts.File) || opts.Folder == "" || opts.Folder != filepath.Base(opts.Folder) ||
		opts.Folder == "." || opts.Folder == ".." || strings.HasPrefix(opts.Folder, statePrefix) {
		return fmt.Errorf("choose a car file in a mod's cars folder")
	}
	source, err := os.Open(opts.Source)
	if err != nil {
		return err
	}
	content, err := io.ReadAll(io.LimitReader(source, maxCarFile+1))
	source.Close()
	if err != nil {
		return err
	}
	if len(content) == 0 || len(content) > maxCarFile {
		return fmt.Errorf("the car file is empty or too large")
	}
	folderName := filepath.Join(m.mods, opts.Folder)
	for _, name := range []string{folderName, filepath.Join(folderName, "cars")} {
		if info, err := m.fs.Lstat(name); err != nil || !info.IsDir() {
			return fmt.Errorf("mod folder %s has no cars folder of its own", opts.Folder)
		}
	}
	target := filepath.Join(folderName, filepath.FromSlash(opts.File))
	if info, err := m.fs.Lstat(target); err != nil || !info.Mode().IsRegular() {
		return fmt.Errorf("%s is missing from %s", opts.File, opts.Folder)
	}

	// The record that owns the folder, when its contents are still the ones the app knows.
	owner, at := "", -1
	for key, item := range db.Mods {
		for i, dir := range item.Current.Folders {
			if strings.EqualFold(dir.ID, opts.Folder) && m.verifyFolder(filepath.Join(m.mods, dir.ID), dir.Hash) == nil {
				owner, at = key, i
			}
		}
	}

	work, err := mkdirTemp(m.fs, m.state, "txn-")
	if err != nil {
		return err
	}
	defer m.fs.RemoveAll(work)
	// The file is replaced, never written in place: rollback copies may share it (hard links).
	fresh, old := filepath.Join(work, "new.ini"), filepath.Join(work, "old.ini")
	file, err := m.fs.OpenFile(fresh, os.O_WRONLY|os.O_CREATE|os.O_EXCL)
	if err != nil {
		return err
	}
	_, err = file.Write(content)
	if err == nil {
		err = file.Sync()
	}
	if err = errors.Join(err, file.Close()); err != nil {
		return err
	}
	if err := m.fs.Move(target, old); err != nil {
		return err
	}
	restore := func(cause error) error {
		if err := m.fs.Remove(target); err != nil && !errors.Is(err, os.ErrNotExist) {
			return errors.Join(cause, err)
		}
		return errors.Join(cause, m.fs.Move(old, target))
	}
	if err := m.fs.Move(fresh, target); err != nil {
		return restore(err)
	}
	if err := m.fs.SyncDir(filepath.Dir(target)); err != nil {
		return restore(err)
	}
	if owner == "" {
		return nil
	}
	digest, err := fingerprint(m.fs, filepath.Join(m.mods, db.Mods[owner].Current.Folders[at].ID))
	if err != nil {
		return restore(err)
	}
	was := db.Mods[owner].Current.Folders[at].Hash
	db.Mods[owner].Current.Folders[at].Hash = digest
	if err := m.writeJSON("state.json", db); err != nil {
		db.Mods[owner].Current.Folders[at].Hash = was
		return restore(err)
	}
	return nil
}
