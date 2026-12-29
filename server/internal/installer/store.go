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

var keyPattern = regexp.MustCompile(`^(gt[34]r|specii|tt-rspec)-([a-z0-9][a-z0-9-]{1,79})$`)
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
	fs    FileSystem
	mods  string
	state string
}

type Options struct {
	Command, ModsDir, Key, Version, Archive, SHA256 string
	AllowOverlaps                                   bool
	Converter, DiscImage, TextureDumps              string
	CarPort                                         string
	// RunCarPort runs the converter in this process instead of the CarPort program (Android, where an app runs no
	// programs of its own): args are the program's arguments, and its report goes to out.
	RunCarPort func(ctx context.Context, args []string, out io.Writer) error
	// FS, when set, is the folder that holds the mods folder and ModsDir is the mods folder's name in it (Android:
	// the game's documents provider). Otherwise ModsDir is a real path.
	FS FileSystem
	// TempDir holds the downloaded ZIP's verified copy when FS has no real path ("": the system's).
	TempDir string
	// DiscCars installs cars of the other game's disc (OtherDisc), converted by CarPort with this game's disc
	// (DiscImage) for their donors, in place of a downloaded ZIP: Cars are their labels on that disc, or "all".
	DiscCars  bool
	OtherDisc string
	Cars      []string
	// Game is the game whose mods folder it is, when that is not the key's: specii for a GT4 Revisited mod.
	Game string
	// Name is the new folder name of a disc set (rename).
	Name string
	// Folder and File name a mod's car file ("cars/<label>.ini") that edit replaces with the contents of Source.
	Folder, File, Source string
}

type Result struct {
	Installed []Installation `json:"installed"`
	Conflicts []string       `json:"conflicts,omitempty"`
}

var ErrOverlap = errors.New("mod content overlaps other installed mods")

func Run(ctx context.Context, opts Options) (Result, error) {
	var result Result
	if opts.Command != "list" && opts.Command != "edit" && !keyPattern.MatchString(opts.Key) {
		return result, fmt.Errorf("invalid game or mod key")
	}
	// GT4 SpecII Revisited shares GT4 Revisited's mods folder: its own keys are only its conversions of GT3 disc cars.
	if opts.Command == "install" && strings.HasPrefix(opts.Key, "specii-") && !opts.DiscCars {
		return result, fmt.Errorf("GT4 SpecII Revisited installs only GT3 disc cars")
	}
	if opts.Command == "install" && opts.DiscCars {
		if !versionPattern.MatchString(opts.Version) || opts.CarPort == "" || len(opts.Cars) == 0 {
			return result, fmt.Errorf("disc cars need a version, the converter and the cars to convert")
		}
	} else if opts.Command == "install" &&
		(!versionPattern.MatchString(opts.Version) || !checksumPattern.MatchString(opts.SHA256) || opts.Archive == "") {
		return result, fmt.Errorf("a version, ZIP path and SHA-256 are required")
	}
	var m Manager
	if opts.FS != nil {
		if opts.ModsDir == "" || opts.ModsDir != filepath.Base(opts.ModsDir) || opts.ModsDir == "." || opts.ModsDir == ".." {
			return result, fmt.Errorf("choose an existing mods directory")
		}
		m.fs, m.mods = opts.FS, opts.ModsDir
	} else {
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
		local, err := openLocalFS(filepath.Dir(real))
		if err != nil {
			return result, err
		}
		defer local.Close()
		m.fs, m.mods = local, filepath.Base(real)
	}
	if info, err := m.fs.Lstat(m.mods); err != nil || !info.IsDir() {
		return result, fmt.Errorf("choose an existing mods directory")
	}
	hash := sha256.Sum256([]byte(m.mods))
	m.state = fmt.Sprintf(statePrefix+"%x", hash[:6])
	if strings.HasPrefix(m.mods, statePrefix) {
		return result, fmt.Errorf("the mod manager state directory cannot hold game mods")
	}
	root := m.fs

	if opts.Command == "list" {
		if _, err := root.Lstat(m.state); errors.Is(err, fs.ErrNotExist) {
			return Result{Installed: []Installation{}}, nil
		}
	}
	if err := root.Mkdir(m.state); err != nil && !errors.Is(err, fs.ErrExist) {
		return result, err
	}
	if opts.Command != "list" {
		if err := root.SyncDir("."); err != nil {
			return result, err
		}
	}
	if info, err := root.Lstat(m.state); err != nil || !info.IsDir() {
		return result, fmt.Errorf("invalid mod manager state directory")
	}
	lock, err := root.OpenFile(filepath.Join(m.state, "lock"), os.O_RDWR|os.O_CREATE)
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
	if retired := m.healOwners(&db); len(retired) != 0 && opts.Command != "list" {
		// A ledger from before folders were claimed (1.5.0 and older) can list one folder under two mods, which made
		// every operation fail with "invalid managed folder". The repaired ledger is kept before the stale backups go.
		if err := m.writeJSON("state.json", db); err != nil {
			return result, err
		}
		m.retire(retired)
	}
	if err := validateLedger(db); err != nil {
		return result, err
	}
	if err := m.recover(db.Last); err != nil {
		return result, fmt.Errorf("recover previous operation: %w", err)
	}
	switch opts.Command {
	case "list":
	case "install", "rollback", "uninstall", "remove-cars":
		result.Conflicts, err = m.change(ctx, &db, opts)
		if err != nil {
			return result, err
		}
	case "rename":
		if err := m.rename(&db, opts); err != nil {
			return result, err
		}
	case "edit":
		if err := m.edit(&db, opts); err != nil {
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
			if err := m.fs.RemoveAll(filepath.Join(m.state, current.Previous.Backup)); err != nil {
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

	workRel, err := mkdirTemp(m.fs, m.state, "txn-")
	if err != nil {
		return nil, err
	}
	keepWork := false
	defer func() {
		if !keepWork {
			m.fs.RemoveAll(workRel)
		}
	}()
	txn := filepath.Base(workRel)
	outgoing := filepath.Join(workRel, "outgoing")
	if err := m.fs.Mkdir(outgoing); err != nil {
		return nil, err
	}

	next := Release{Version: opts.Version}
	incoming := filepath.Join(workRel, "incoming")
	switch opts.Command {
	case "install":
		if opts.DiscCars {
			if work := m.fs.Local(workRel); work != "" {
				next.Folders, err = stageDiscCars(ctx, opts, work)
			} else {
				next.Folders, err = stageLocally(opts, m.fs, workRel, func(local *localFS) ([]folder, error) {
					return stageDiscCars(ctx, opts, local.path)
				})
			}
			if err != nil {
				return nil, err
			}
			// Disc car imports add to the existing set. Only the selected cars were converted;
			// carry the remaining files into the transaction before replacing the folder.
			// The set's folder is kept even when the app has no record of it (a mods folder
			// copied from another device, a lost state directory): imports never drop cars.
			_, slug, _ := strings.Cut(opts.Key, "-")
			if discCarsSlug.MatchString(slug) {
				owned := make(map[string]bool)
				for key, other := range db.Mods {
					if key != opts.Key {
						for _, dir := range other.Current.Folders {
							owned[strings.ToLower(dir.ID)] = true
						}
					}
				}
				for i := range next.Folders {
					dir := &next.Folders[i]
					id := strings.ToLower(dir.ID)
					source := ""
					if managed[id] {
						source = dir.ID
					} else if !owned[id] {
						if source, err = m.existing(dir.ID); err != nil {
							return nil, err
						}
					}
					if source != "" {
						if info, err := m.fs.Lstat(filepath.Join(m.mods, source)); err != nil || !info.IsDir() {
							continue
						}
						destination := filepath.Join(incoming, dir.ID)
						if err := preserveDiscFiles(ctx, m.fs, filepath.Join(m.mods, source), destination); err != nil {
							return nil, err
						}
						dir.Hash, err = fingerprint(m.fs, destination)
						if err != nil {
							return nil, err
						}
						if err := syncTree(m.fs, destination); err != nil {
							return nil, err
						}
					}
				}
			}
			break
		}
		next.Folders, err = stageArchive(ctx, opts, m.fs, workRel)
		if err != nil {
			return nil, err
		}
	case "remove-cars":
		next.Version = current.Current.Version
		if next.Folders, err = m.stageRemoveCars(ctx, opts, current.Current, incoming); err != nil {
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
	retired, err := m.claim(db, opts.Key, next.Folders)
	if err != nil {
		return nil, err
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

	if err := m.fs.SyncDir(workRel); err != nil {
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
	m.retire(retired)
	if opts.Command == "uninstall" || !installed || refresh {
		keepWork = false
	}
	return conflicts, nil
}

// claim makes sure no other mod's record owns a folder of the release about to be put in place for key. A record whose
// folders were all deleted outside the app is dropped (its rollback copy is returned, to go once the change is
// committed); one still in place is a refusal. Two records owning one folder make the ledger invalid.
func (m Manager) claim(db *ledger, key string, folders []folder) ([]string, error) {
	want := make(map[string]bool, len(folders))
	for _, dir := range folders {
		want[strings.ToLower(dir.ID)] = true
	}
	var retired []string
	for other, item := range db.Mods {
		if other == key {
			continue
		}
		for _, dir := range item.Current.Folders {
			if !want[strings.ToLower(dir.ID)] {
				continue
			}
			if !m.removedElsewhere(item.Current) {
				return nil, fmt.Errorf("folder %s belongs to the installed mod %s: uninstall it first", dir.ID, other)
			}
			if item.Previous != nil && transactionPattern.MatchString(item.Previous.Backup) {
				retired = append(retired, item.Previous.Backup)
			}
			delete(db.Mods, other)
			break
		}
	}
	return retired, nil
}

// healOwners repairs a ledger in which one folder is owned by several mods' current releases: the mod whose recorded
// fingerprint still matches the folder keeps it (the first by key when none or several do), the others' records go.
// Their files are left alone; the rollback copies of the dropped records are returned for removal.
func (m Manager) healOwners(db *ledger) []string {
	if db.Mods == nil {
		return nil
	}
	owners := make(map[string][]string)
	for key, item := range db.Mods {
		for _, dir := range item.Current.Folders {
			id := strings.ToLower(dir.ID)
			owners[id] = append(owners[id], key)
		}
	}
	var retired []string
	for _, keys := range owners {
		if len(keys) < 2 {
			continue
		}
		slices.Sort(keys)
		keep := ""
		for _, key := range keys {
			item, ok := db.Mods[key]
			if !ok {
				continue
			}
			if keep == "" {
				keep = key
			}
			if m.releaseInPlace(item.Current) {
				keep = key
				break
			}
		}
		for _, key := range keys {
			item, ok := db.Mods[key]
			if !ok || key == keep {
				continue
			}
			if item.Previous != nil && transactionPattern.MatchString(item.Previous.Backup) {
				retired = append(retired, item.Previous.Backup)
			}
			delete(db.Mods, key)
		}
	}
	return retired
}

// releaseInPlace reports a release whose every folder is in the mods directory as recorded.
func (m Manager) releaseInPlace(r Release) bool {
	for _, dir := range r.Folders {
		if !folderPattern.MatchString(dir.ID) || m.verifyFolder(filepath.Join(m.mods, dir.ID), dir.Hash) != nil {
			return false
		}
	}
	return len(r.Folders) != 0
}

// retire removes the rollback copies of records the ledger no longer has. A failure only leaves a stray directory.
func (m Manager) retire(backups []string) {
	for _, backup := range backups {
		if transactionPattern.MatchString(backup) {
			m.fs.RemoveAll(filepath.Join(m.state, backup))
		}
	}
}

// existing returns the name of the mods directory's entry that is id (letter case aside), or "" when there is none.
func (m Manager) existing(id string) (string, error) {
	entries, err := m.fs.ReadDir(m.mods)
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
		if _, err := m.fs.Lstat(filepath.Join(m.mods, dir.ID)); !errors.Is(err, fs.ErrNotExist) {
			return false
		}
	}
	return true
}

func (m Manager) verifyFolder(name, hash string) error {
	info, err := m.fs.Lstat(name)
	if err != nil || !info.IsDir() {
		return fmt.Errorf("managed folder %s is missing or no longer a directory", filepath.Base(name))
	}
	actual, err := fingerprint(m.fs, name)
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
		err := scanContent(m.fs, filepath.Join(incoming, dir.ID), func(key string) { content[key] = true })
		if err != nil {
			return nil, err
		}
	}
	entries, err := m.fs.ReadDir(m.mods)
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
		err := scanContent(m.fs, filepath.Join(m.mods, id), func(key string) {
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

func scanContent(fsys FileSystem, root string, match func(string)) error {
	return walk(fsys, root, func(path string, entry fs.DirEntry) error {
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
	work := filepath.Join(m.state, j.ID)
	if committed == j.ID {
		if j.Retire != "" {
			// Retired backups are never used by the committed ledger. A
			// cleanup failure can leave an old snapshot for manual recovery.
			m.fs.RemoveAll(filepath.Join(m.state, j.Retire))
		}
	} else {
		for j.Started > 0 {
			move := j.Moves[j.Started-1]
			_, sourceErr := m.fs.Lstat(move.From)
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
		m.fs.RemoveAll(work)
	}
	for _, name := range []string{"pending.json", "pending.json.new"} {
		if err := m.fs.Remove(filepath.Join(m.state, name)); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
	}
	return m.fs.SyncDir(m.state)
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
	info, err := m.fs.Lstat(from)
	if err != nil || !info.IsDir() {
		return fmt.Errorf("source folder %s is unavailable", filepath.Base(from))
	}
	if _, err := m.fs.Lstat(to); !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("destination folder %s is occupied or unavailable", filepath.Base(to))
	}
	if err := m.fs.Move(from, to); err != nil {
		return err
	}
	return errors.Join(m.fs.SyncDir(filepath.Dir(from)), m.fs.SyncDir(filepath.Dir(to)))
}

// A state file is replaced in three steps, as a documents provider never moves a file over another: the new content
// is written to "<name>.new", the old file removed, and "<name>.new" moved to its name. Until the old file is gone it
// is the valid one; after that, "<name>.new" (complete before the removal) is.

func (m Manager) readJSON(name string, value any) error {
	file, err := m.fs.OpenFile(filepath.Join(m.state, name), os.O_RDONLY)
	if errors.Is(err, fs.ErrNotExist) {
		file, err = m.fs.OpenFile(filepath.Join(m.state, name+".new"), os.O_RDONLY)
	}
	if err != nil {
		return err
	}
	defer file.Close()
	return json.NewDecoder(io.LimitReader(file, 32<<20)).Decode(value)
}

func (m Manager) writeJSON(name string, value any) error {
	target := filepath.Join(m.state, name)
	pending := target + ".new"
	if _, err := m.fs.Lstat(target); errors.Is(err, fs.ErrNotExist) {
		// An earlier replacement stopped after removing the old file: finish it.
		if err := m.fs.Move(pending, target); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
	}
	if err := m.fs.Remove(pending); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	file, err := m.fs.OpenFile(pending, os.O_WRONLY|os.O_CREATE|os.O_EXCL)
	if err != nil {
		return err
	}
	err = json.NewEncoder(file).Encode(value)
	if err == nil {
		err = file.Sync()
	}
	if err = errors.Join(err, file.Close()); err != nil {
		m.fs.Remove(pending)
		return err
	}
	if err := m.fs.SyncDir(m.state); err != nil {
		return err
	}
	if err := m.fs.Remove(target); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if err := m.fs.Move(pending, target); err != nil {
		return err
	}
	return m.fs.SyncDir(m.state)
}
