package installer

import (
	"crypto/rand"
	"errors"
	"fmt"
	"io/fs"
	"math/big"
	"os"
	"path/filepath"
	"sort"
)

// FileSystem is the folder that holds the game's mods folder, as the installer uses it. Names are relative to it and
// separated by the platform's separator. On desktops it is a real folder (localFS). On Android it is the game's user
// data folder reached through the game's documents provider: there a move never replaces an existing name, creating
// an existing name fails, and folders cannot be synced.
type FileSystem interface {
	Lstat(name string) (fs.FileInfo, error)
	// ReadDir lists a folder's entries, sorted by name.
	ReadDir(name string) ([]fs.DirEntry, error)
	// OpenFile opens a file with os.O_RDONLY, os.O_WRONLY or os.O_RDWR, and os.O_CREATE, os.O_EXCL or os.O_TRUNC.
	OpenFile(name string, flag int) (*os.File, error)
	// Mkdir makes a folder; fs.ErrExist when the name is taken.
	Mkdir(name string) error
	// Move moves a file or folder to a name that must be free; the destination may be in another folder.
	Move(from, to string) error
	// Remove removes a file or an empty folder; RemoveAll removes a folder with everything in it.
	Remove(name string) error
	RemoveAll(name string) error
	// SyncDir makes a folder's entries durable where the platform can.
	SyncDir(name string) error
	// Local is the name's real path, or "" when the folder has none (a documents provider): the converters, which
	// run as programs, need one.
	Local(name string) string
	Close() error
}

// localFS is a real folder.
type localFS struct {
	path string
	root *os.Root
}

func openLocalFS(path string) (*localFS, error) {
	root, err := os.OpenRoot(path)
	if err != nil {
		return nil, err
	}
	return &localFS{path: path, root: root}, nil
}

func (l *localFS) Lstat(name string) (fs.FileInfo, error) { return l.root.Lstat(name) }

func (l *localFS) ReadDir(name string) ([]fs.DirEntry, error) {
	dir, err := l.root.Open(name)
	if err != nil {
		return nil, err
	}
	defer dir.Close()
	entries, err := dir.ReadDir(-1)
	sort.Slice(entries, func(i, j int) bool { return entries[i].Name() < entries[j].Name() })
	return entries, err
}

func (l *localFS) OpenFile(name string, flag int) (*os.File, error) {
	perm := os.FileMode(0644)
	if isStateName(name) {
		perm = 0600
	}
	return l.root.OpenFile(name, flag, perm)
}

func (l *localFS) Mkdir(name string) error { return l.root.Mkdir(name, 0755) }

func (l *localFS) Move(from, to string) error {
	if _, err := l.root.Lstat(to); !errors.Is(err, fs.ErrNotExist) {
		if err == nil {
			err = fs.ErrExist
		}
		return &fs.PathError{Op: "move", Path: to, Err: err}
	}
	return l.root.Rename(from, to)
}

func (l *localFS) Remove(name string) error    { return l.root.Remove(name) }
func (l *localFS) RemoveAll(name string) error { return l.root.RemoveAll(name) }
func (l *localFS) SyncDir(name string) error   { return syncDirectory(filepath.Join(l.path, name)) }
func (l *localFS) Local(name string) string    { return filepath.Join(l.path, name) }
func (l *localFS) Close() error                { return l.root.Close() }

func isStateName(name string) bool {
	first, _, _ := cutPath(name)
	return len(first) > len(statePrefix) && first[:len(statePrefix)] == statePrefix
}

const statePrefix = ".gtmodmanager-"

func cutPath(name string) (string, string, bool) {
	for i := 0; i < len(name); i++ {
		if os.IsPathSeparator(name[i]) {
			return name[:i], name[i+1:], true
		}
	}
	return name, "", false
}

// mkdirAll makes a folder and its missing parents.
func mkdirAll(fsys FileSystem, name string) error {
	if name == "." || name == "" {
		return nil
	}
	if info, err := fsys.Lstat(name); err == nil {
		if !info.IsDir() {
			return fmt.Errorf("%s is not a folder", name)
		}
		return nil
	}
	if err := mkdirAll(fsys, filepath.Dir(name)); err != nil {
		return err
	}
	if err := fsys.Mkdir(name); err != nil && !errors.Is(err, fs.ErrExist) {
		return err
	}
	return nil
}

// mkdirTemp makes a new folder "<prefix><digits>" in dir and returns its name.
func mkdirTemp(fsys FileSystem, dir, prefix string) (string, error) {
	for range 100 {
		n, err := rand.Int(rand.Reader, big.NewInt(1<<62))
		if err != nil {
			return "", err
		}
		name := filepath.Join(dir, fmt.Sprintf("%s%d", prefix, n))
		if err := fsys.Mkdir(name); err == nil {
			return name, nil
		} else if !errors.Is(err, fs.ErrExist) {
			return "", err
		}
	}
	return "", fmt.Errorf("could not make a temporary folder in %s", dir)
}

// walk calls fn for root and everything below it, folders before their contents, in name order. Symbolic links are
// reported, not followed.
func walk(fsys FileSystem, root string, fn func(name string, entry fs.DirEntry) error) error {
	info, err := fsys.Lstat(root)
	if err != nil {
		return err
	}
	return walkEntry(fsys, root, fs.FileInfoToDirEntry(info), fn)
}

func walkEntry(fsys FileSystem, name string, entry fs.DirEntry, fn func(string, fs.DirEntry) error) error {
	if err := fn(name, entry); err != nil || !entry.IsDir() {
		return err
	}
	children, err := fsys.ReadDir(name)
	if err != nil {
		return err
	}
	for _, child := range children {
		if err := walkEntry(fsys, filepath.Join(name, child.Name()), child, fn); err != nil {
			return err
		}
	}
	return nil
}
