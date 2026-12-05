package installer

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

var keyPattern = regexp.MustCompile(`^gt[34]r-[a-z0-9][a-z0-9-]{1,79}$`)
var versionPattern = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._-]{0,39}$`)
var checksumPattern = regexp.MustCompile(`^[0-9a-f]{64}$`)
var folderPattern = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._-]{0,95}$`)
var transactionPattern = regexp.MustCompile(`^txn-[0-9]+$`)

type Release struct {
	Version string   `json:"version"`
	Folders []folder `json:"folders"`
	Backup  string   `json:"backup,omitempty"`
}

type Installation struct {
	Key      string   `json:"key"`
	Current  Release  `json:"current"`
	Previous *Release `json:"previous,omitempty"`
}

type ledger struct {
	Last string                  `json:"last,omitempty"`
	Mods map[string]Installation `json:"mods"`
}

type relocation struct {
	From string
	To   string
}

type journal struct {
	ID      string
	Started int
	Moves   []relocation
	Retire  string
}

type Manager struct {
	parent string
	mods   string
	state  string
	root   *os.Root
}

type Options struct {
	Command, ModsDir, Key, Version, Archive, SHA256 string
	AllowOverlaps                                   bool
	Converter, DiscImage, TextureDumps              string
	CarPort                                         string
}

type Result struct {
	Installed []Installation `json:"installed"`
	Conflicts []string       `json:"conflicts,omitempty"`
}

var ErrOverlap = errors.New("mod content overlaps other installed mods")

func Run(ctx context.Context, opts Options) (Result, error) {
	var result Result
	if opts.Command != "list" && !keyPattern.MatchString(opts.Key) {
		return result, fmt.Errorf("invalid game or mod key")
	}
	if opts.Command == "install" &&
		(!versionPattern.MatchString(opts.Version) || !checksumPattern.MatchString(opts.SHA256) || opts.Archive == "") {
		return result, fmt.Errorf("a version, ZIP path and SHA-256 are required")
	}
	absolute, err := filepath.Abs(opts.ModsDir)
	if err != nil || opts.ModsDir == "" {
		return result, fmt.Errorf("choose an existing mods directory")
	}
	real, err := filepath.EvalSymlinks(absolute)
	if err != nil {
		return result, err
	}
	info, err := os.Stat(real)
	if err != nil || !info.IsDir() || filepath.Dir(real) == real {
		return result, fmt.Errorf("choose an existing mods directory")
	}
	hash := sha256.Sum256([]byte(filepath.Base(real)))
	m := Manager{parent: filepath.Dir(real), mods: filepath.Base(real), state: fmt.Sprintf(".gtmodmanager-%x", hash[:6])}
	if strings.HasPrefix(m.mods, ".gtmodmanager-") {
		return result, fmt.Errorf("the mod manager state directory cannot hold game mods")
	}
	root, err := os.OpenRoot(m.parent)
	if err != nil {
		return result, err
	}
	m.root = root
	defer root.Close()

	if opts.Command == "list" {
		if _, err := root.Lstat(m.state); errors.Is(err, fs.ErrNotExist) {
			return Result{Installed: []Installation{}}, nil
		}
	}
	if err := root.Mkdir(m.state, 0700); err != nil && !errors.Is(err, fs.ErrExist) {
		return result, err
	}
	if opts.Command != "list" {
		if err := syncDirectory(m.parent); err != nil {
			return result, err
		}
	}
	if info, err := root.Lstat(m.state); err != nil || !info.IsDir() {
		return result, fmt.Errorf("invalid mod manager state directory")
	}
	lock, err := root.OpenFile(filepath.Join(m.state, "lock"), os.O_RDWR|os.O_CREATE, 0600)
	if err != nil {
		return result, err
	}
	defer lock.Close()
	if err := acquireLock(lock); err != nil {
		return result, fmt.Errorf("another mod operation is active or storage cannot be locked: %w", err)
	}
	db := ledger{Mods: make(map[string]Installation)}
	if err := m.readJSON("state.json", &db); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return result, err
	}
	if err := validateLedger(db); err != nil {
		return result, err
	}
	if err := m.recover(db.Last); err != nil {
		return result, fmt.Errorf("recover previous operation: %w", err)
	}
	switch opts.Command {
	case "list":
	case "install", "rollback", "uninstall":
		result.Conflicts, err = m.change(ctx, &db, opts)
		if err != nil {
			return result, err
		}
	default:
		return result, fmt.Errorf("unknown mod operation")
	}
	result.Installed = make([]Installation, 0, len(db.Mods))
	for _, item := range db.Mods {
		result.Installed = append(result.Installed, item)
	}
	slices.SortFunc(result.Installed, func(a, b Installation) int { return strings.Compare(a.Key, b.Key) })
	return result, nil
}

func validateLedger(db ledger) error {
	if db.Mods == nil || (db.Last != "" && !transactionPattern.MatchString(db.Last)) {
		return fmt.Errorf("invalid mod manager state")
	}
	owned := make(map[string]bool)
	backups := make(map[string]bool)
	for key, item := range db.Mods {
		if !keyPattern.MatchString(key) || key != item.Key || item.Current.Backup != "" {
			return fmt.Errorf("invalid managed mod entry")
		}
		for _, release := range []*Release{&item.Current, item.Previous} {
			if release == nil {
				continue
			}
			if !versionPattern.MatchString(release.Version) || len(release.Folders) == 0 {
				return fmt.Errorf("invalid managed version")
			}
			ids := make(map[string]bool)
			for _, dir := range release.Folders {
				id := strings.ToLower(dir.ID)
				if !folderPattern.MatchString(dir.ID) || !checksumPattern.MatchString(dir.Hash) || ids[id] ||
					(release == &item.Current && owned[id]) {
					return fmt.Errorf("invalid managed folder")
				}
				ids[id] = true
				if release == &item.Current {
					owned[id] = true
				}
			}
		}
		if previous := item.Previous; previous != nil {
			if !transactionPattern.MatchString(previous.Backup) || backups[previous.Backup] {
				return fmt.Errorf("invalid rollback location")
			}
			backups[previous.Backup] = true
		}
	}
	return nil
}

func (m Manager) change(ctx context.Context, db *ledger, opts Options) ([]string, error) {
	current, installed := db.Mods[opts.Key]
	if installed && m.removedElsewhere(current.Current) {
		// Every folder of the installed version was deleted outside the app (the game's own Mods screen, a file manager):
		// the record goes, with its rollback copy, and an install proceeds as a new one.
		if current.Previous != nil && current.Previous.Backup != "" && transactionPattern.MatchString(current.Previous.Backup) {
			if err := m.root.RemoveAll(filepath.Join(m.state, current.Previous.Backup)); err != nil {
				return nil, err
			}
		}
		delete(db.Mods, opts.Key)
		if err := m.writeJSON("state.json", db); err != nil {
			return nil, err
		}
		if opts.Command != "install" {
			return nil, nil
		}
		current, installed = Installation{}, false
	}
	if !installed && opts.Command != "install" {
		return nil, fmt.Errorf("this mod is not managed by the app")
	}
	// A car conversion reinstalls over the same version (a newer converter, or the player's own disc): the converted
	// folders are replaced and the rollback copy stays the one from before.
	refresh := opts.Command == "install" && installed && current.Current.Version == opts.Version
	if refresh && opts.CarPort == "" {
		return nil, fmt.Errorf("this version is already installed")
	}
	if opts.Command == "rollback" && current.Previous == nil {
		return nil, fmt.Errorf("there is no previous version to restore")
	}
	managed := make(map[string]bool)
	for _, dir := range current.Current.Folders {
		managed[strings.ToLower(dir.ID)] = true
		if err := m.verifyFolder(filepath.Join(m.mods, dir.ID), dir.Hash); err != nil {
			return nil, err
		}
	}

	work, err := os.MkdirTemp(filepath.Join(m.parent, m.state), "txn-")
	if err != nil {
		return nil, err
	}
	keepWork := false
	defer func() {
		if !keepWork {
			os.RemoveAll(work)
		}
	}()
	txn := filepath.Base(work)
	workRel := filepath.Join(m.state, txn)
	outgoing := filepath.Join(workRel, "outgoing")
	if err := m.root.Mkdir(outgoing, 0700); err != nil {
		return nil, err
	}

	next := Release{Version: opts.Version}
	incoming := filepath.Join(workRel, "incoming")
	switch opts.Command {
	case "install":
		next.Folders, err = stageArchive(ctx, opts, work)
		if err != nil {
			return nil, err
		}
		if err := m.root.Remove(filepath.Join(workRel, "archive.zip")); err != nil {
			return nil, err
		}
	case "rollback":
		next = *current.Previous
		incoming = filepath.Join(m.state, next.Backup, "outgoing")
		next.Backup = ""
		for _, dir := range next.Folders {
			if err := m.verifyFolder(filepath.Join(incoming, dir.ID), dir.Hash); err != nil {
				return nil, err
			}
		}
	}
	// A folder of the new release already in the mods directory that no mod of the app owns (the same pack put there by
	// hand, or by another tool) is replaced: it leaves with this transaction.
	var adopted []string
	if opts.Command == "install" {
		owned := make(map[string]bool)
		for key, other := range db.Mods {
			if key == opts.Key {
				continue
			}
			for _, dir := range other.Current.Folders {
				owned[strings.ToLower(dir.ID)] = true
			}
		}
		for _, dir := range next.Folders {
			id := strings.ToLower(dir.ID)
			if managed[id] || owned[id] {
				continue
			}
			name, err := m.existing(dir.ID)
			if err != nil {
				return nil, err
			}
			if name != "" {
				adopted = append(adopted, name)
				managed[id] = true
			}
		}
	}
	conflicts, err := m.conflicts(incoming, next.Folders, managed)
	if err != nil {
		return nil, err
	}
	if len(conflicts) != 0 && !opts.AllowOverlaps {
		return conflicts, ErrOverlap
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	if err := syncDirectory(work); err != nil {
		return nil, err
	}
	j := journal{ID: txn}
	for _, dir := range current.Current.Folders {
		j.Moves = append(j.Moves, relocation{From: filepath.Join(m.mods, dir.ID), To: filepath.Join(outgoing, dir.ID)})
	}
	for _, name := range adopted {
		j.Moves = append(j.Moves, relocation{From: filepath.Join(m.mods, name), To: filepath.Join(outgoing, name)})
	}
	for _, dir := range next.Folders {
		j.Moves = append(j.Moves, relocation{From: filepath.Join(incoming, dir.ID), To: filepath.Join(m.mods, dir.ID)})
	}
	if current.Previous != nil && !refresh {
		j.Retire = current.Previous.Backup
	}
	if opts.Command == "uninstall" {
		delete(db.Mods, opts.Key)
	} else {
		entry := Installation{Key: opts.Key, Current: next}
		if refresh {
			entry.Previous = current.Previous
		} else if installed {
			previous := current.Current
			previous.Backup = txn
			entry.Previous = &previous
		}
		db.Mods[opts.Key] = entry
	}
	db.Last = txn
	if err := m.writeJSON("pending.json", j); err != nil {
		return nil, err
	}
	keepWork = true
	applyErr := m.apply(&j)
	if applyErr == nil {
		applyErr = m.writeJSON("state.json", db)
	}
	// The ledger is the authoritative commit marker if the last write
	// completed but syncing its parent directory returned an error.
	var persisted ledger
	if applyErr == nil {
		persisted = *db
	} else if err := m.readJSON("state.json", &persisted); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, errors.Join(applyErr, err)
	}
	if err := m.recover(persisted.Last); err != nil {
		return nil, errors.Join(applyErr, err)
	}
	if applyErr != nil {
		return nil, applyErr
	}
	if opts.Command == "uninstall" || !installed || refresh {
		keepWork = false
	}
	return conflicts, nil
}

// existing returns the name of the mods directory's entry that is id (letter case aside), or "" when there is none.
func (m Manager) existing(id string) (string, error) {
	dir, err := m.root.Open(m.mods)
	if err != nil {
		return "", err
	}
	entries, err := dir.ReadDir(-1)
	dir.Close()
	if err != nil {
		return "", err
	}
	for _, entry := range entries {
		if strings.EqualFold(entry.Name(), id) {
			return entry.Name(), nil
		}
	}
	return "", nil
}

// removedElsewhere reports a release none of whose folders is left in the mods directory.
func (m Manager) removedElsewhere(r Release) bool {
	if len(r.Folders) == 0 {
		return false
	}
	for _, dir := range r.Folders {
		if _, err := m.root.Lstat(filepath.Join(m.mods, dir.ID)); !errors.Is(err, fs.ErrNotExist) {
			return false
		}
	}
	return true
}

func (m Manager) verifyFolder(name, hash string) error {
	info, err := m.root.Lstat(name)
	if err != nil || !info.IsDir() {
		return fmt.Errorf("managed folder %s is missing or no longer a directory", filepath.Base(name))
	}
	actual, err := fingerprint(filepath.Join(m.parent, name))
	if err != nil || actual != hash {
		return fmt.Errorf("managed folder %s has changed outside the app", filepath.Base(name))
	}
	return nil
}

func (m Manager) conflicts(incoming string, folders []folder, managed map[string]bool) ([]string, error) {
	if len(folders) == 0 {
		return nil, nil
	}
	desired := make(map[string]bool)
	content := make(map[string]bool)
	for _, dir := range folders {
		desired[strings.ToLower(dir.ID)] = true
		err := scanContent(filepath.Join(m.parent, incoming, dir.ID), func(key string) { content[key] = true })
		if err != nil {
			return nil, err
		}
	}
	existing, err := m.root.Open(m.mods)
	if err != nil {
		return nil, err
	}
	entries, err := existing.ReadDir(-1)
	existing.Close()
	if err != nil {
		return nil, err
	}
	var matches []string
	for _, entry := range entries {
		id := entry.Name()
		if managed[strings.ToLower(id)] {
			continue
		}
		if desired[strings.ToLower(id)] {
			return nil, fmt.Errorf("folder %s is already in use and is not owned by this mod", id)
		}
		if !entry.IsDir() {
			continue
		}
		err := scanContent(filepath.Join(m.parent, m.mods, id), func(key string) {
			if content[key] && len(matches) < 100 {
				matches = append(matches, id+": "+key)
			}
		})
		if err != nil {
			return nil, err
		}
	}
	slices.Sort(matches)
	return slices.Compact(matches), nil
}

func scanContent(root string, match func(string)) error {
	return filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !entry.Type().IsRegular() {
			return nil
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		if key := overlapKey(rel); key != "" {
			match(key)
		}
		return nil
	})
}

func (m Manager) apply(j *journal) error {
	for i, move := range j.Moves {
		j.Started = i + 1
		if err := m.writeJSON("pending.json", j); err != nil {
			return err
		}
		if err := m.move(move.From, move.To); err != nil {
			return err
		}
	}
	return nil
}

func (m Manager) recover(committed string) error {
	var j journal
	if err := m.readJSON("pending.json", &j); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		return err
	}
	if !transactionPattern.MatchString(j.ID) || j.Started < 0 || j.Started > len(j.Moves) ||
		(j.Retire != "" && !transactionPattern.MatchString(j.Retire)) {
		return fmt.Errorf("invalid mod operation journal")
	}
	for _, move := range j.Moves {
		if !m.validMovePath(move.From) || !m.validMovePath(move.To) {
			return fmt.Errorf("invalid path in mod operation journal")
		}
	}
	work := filepath.Join(m.parent, m.state, j.ID)
	if committed == j.ID {
		if j.Retire != "" {
			// Retired backups are never used by the committed ledger. A
			// cleanup failure can leave an old snapshot for manual recovery.
			os.RemoveAll(filepath.Join(m.parent, m.state, j.Retire))
		}
	} else {
		for j.Started > 0 {
			move := j.Moves[j.Started-1]
			_, sourceErr := m.root.Lstat(move.From)
			if errors.Is(sourceErr, fs.ErrNotExist) {
				if err := m.move(move.To, move.From); err != nil {
					return err
				}
			} else if sourceErr != nil {
				return sourceErr
			}
			j.Started--
			if err := m.writeJSON("pending.json", j); err != nil {
				return err
			}
		}
		os.RemoveAll(work)
	}
	if err := m.root.Remove(filepath.Join(m.state, "pending.json")); err != nil {
		return err
	}
	return syncDirectory(filepath.Join(m.parent, m.state))
}

func (m Manager) validMovePath(name string) bool {
	if filepath.Clean(name) != name || !filepath.IsLocal(name) {
		return false
	}
	parts := strings.Split(filepath.ToSlash(name), "/")
	if len(parts) == 2 {
		return parts[0] == m.mods && folderPattern.MatchString(parts[1])
	}
	return len(parts) == 4 && parts[0] == m.state && transactionPattern.MatchString(parts[1]) &&
		(parts[2] == "incoming" || parts[2] == "outgoing") && folderPattern.MatchString(parts[3])
}

func (m Manager) move(from, to string) error {
	info, err := m.root.Lstat(from)
	if err != nil || !info.IsDir() {
		return fmt.Errorf("source folder %s is unavailable", filepath.Base(from))
	}
	if _, err := m.root.Lstat(to); !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("destination folder %s is occupied or unavailable", filepath.Base(to))
	}
	if err := m.root.Rename(from, to); err != nil {
		return err
	}
	return errors.Join(syncDirectory(filepath.Join(m.parent, filepath.Dir(from))), syncDirectory(filepath.Join(m.parent, filepath.Dir(to))))
}

func (m Manager) readJSON(name string, value any) error {
	file, err := m.root.Open(filepath.Join(m.state, name))
	if err != nil {
		return err
	}
	defer file.Close()
	return json.NewDecoder(io.LimitReader(file, 32<<20)).Decode(value)
}

func (m Manager) writeJSON(name string, value any) error {
	file, err := os.CreateTemp(filepath.Join(m.parent, m.state), ".state-")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	err = json.NewEncoder(file).Encode(value)
	if err == nil {
		err = file.Sync()
	}
	err = errors.Join(err, file.Close())
	if err != nil {
		return err
	}
	if err := m.root.Rename(filepath.Join(m.state, filepath.Base(file.Name())), filepath.Join(m.state, name)); err != nil {
		return err
	}
	return syncDirectory(filepath.Join(m.parent, m.state))
}
