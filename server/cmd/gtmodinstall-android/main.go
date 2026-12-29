// Command gtmodinstall-android is the mod installer as a shared library for the Android app (go build
// -buildmode=c-shared). The app cannot reach the game's mods folder by path: it is the game's private user data folder,
// shown to other apps by the game's documents provider. The app passes callbacks (gtmodinstall.h) that use that
// provider, and the installer works through them.
package main

/*
#include <stdlib.h>
#include "gtmodinstall.h"

static int call_lstat(GtmmDocuments *d, const char *path, long long *size, long long *mtime, int *dir) {
	return d->lstat(d->context, path, size, mtime, dir);
}
static char *call_list(GtmmDocuments *d, const char *path, int *error) { return d->list(d->context, path, error); }
static int call_open(GtmmDocuments *d, const char *path, int flags) { return d->open(d->context, path, flags); }
static int call_mkdir(GtmmDocuments *d, const char *path) { return d->mkdir(d->context, path); }
static int call_move(GtmmDocuments *d, const char *from, const char *to) { return d->move(d->context, from, to); }
static int call_remove(GtmmDocuments *d, const char *path) { return d->remove(d->context, path); }
static int has_carport(GtmmDocuments *d) { return d->carport != NULL; }
static int call_carport(GtmmDocuments *d, const char *arguments, char **output) {
	return d->carport(d->context, arguments, output);
}
*/
import "C"

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"syscall"
	"time"
	"unsafe"

	"gtmodmanager/server/internal/installer"
)

func main() {}

type request struct {
	Operation     string `json:"operation"`
	Mods          string `json:"mods"`
	Key           string `json:"key"`
	Version       string `json:"version"`
	Archive       string `json:"archive"`
	SHA256        string `json:"sha256"`
	AllowOverlaps bool   `json:"allowOverlaps"`
	TempDir       string `json:"tempDir"`
	// Car conversions, as the gtmodinstall program's flags: the converter runs in the app (the carport callback).
	CarPort   string `json:"car-port"`
	Disc      string `json:"disc"`
	DiscCars  bool   `json:"disc-cars"`
	OtherDisc string `json:"other-disc"`
	Cars      string `json:"cars"`
	// rename: a disc set's new folder name.
	Name string `json:"name"`
	// A PCSX2 texture pack: converted by the converter in the app too (pcsx2-converter "gtcarport").
	Converter string `json:"pcsx2-converter"`
	// The game the folder belongs to, when the key does not say it (GT4 R-Spec shares GT4 Revisited's keys).
	Game string `json:"game"`
}

type response struct {
	Code   int               `json:"code"`
	Result *installer.Result `json:"result,omitempty"`
	Error  string            `json:"error,omitempty"`
}

// GtmmRun runs one installer operation (a JSON request) in the folder the callbacks reach. It returns a JSON response
// with the same code, result and error as the gtmodinstall program's exit status, standard output and error; free it
// with GtmmFree.
//
//export GtmmRun
func GtmmRun(requestJSON *C.char, docs *C.GtmmDocuments) *C.char {
	var req request
	var resp response
	if err := json.Unmarshal([]byte(C.GoString(requestJSON)), &req); err != nil {
		resp = response{Code: 1, Error: "invalid installer request"}
	} else {
		opts := installer.Options{
			Command: req.Operation, ModsDir: req.Mods, Key: req.Key, Version: req.Version, Archive: req.Archive,
			SHA256: req.SHA256, AllowOverlaps: req.AllowOverlaps, TempDir: req.TempDir, FS: documents{docs},
			DiscImage: req.Disc, DiscCars: req.DiscCars, OtherDisc: req.OtherDisc, Name: req.Name, Game: req.Game,
		}
		if req.Cars != "" {
			opts.Cars = strings.Split(req.Cars, ",")
		}
		if req.CarPort != "" && C.has_carport(docs) != 0 {
			opts.CarPort, opts.RunCarPort = installer.CarPortProgram, documents{docs}.runCarPort
		}
		if req.Converter == installer.CarPortProgram && C.has_carport(docs) != 0 {
			opts.Converter, opts.RunCarPort = installer.CarPortProgram, documents{docs}.runCarPort
		}
		result, err := installer.Run(context.Background(), opts)
		if err == nil || errors.Is(err, installer.ErrOverlap) {
			resp.Result = &result
		}
		if err != nil {
			resp.Code, resp.Error = 1, err.Error()
			if errors.Is(err, installer.ErrOverlap) {
				resp.Code = 2
			}
		}
	}
	data, _ := json.Marshal(resp)
	return C.CString(string(data))
}

//export GtmmFree
func GtmmFree(p *C.char) { C.free(unsafe.Pointer(p)) }

// documents is the folder the app's callbacks reach. Their errors are negated errno values.
type documents struct{ d *C.GtmmDocuments }

func failure(op, name string, code C.int) error {
	err := syscall.Errno(-code)
	switch err {
	case syscall.ENOENT:
		return &fs.PathError{Op: op, Path: name, Err: fs.ErrNotExist}
	case syscall.EEXIST:
		return &fs.PathError{Op: op, Path: name, Err: fs.ErrExist}
	}
	return &fs.PathError{Op: op, Path: name, Err: err}
}

func cpath(name string) *C.char { return C.CString(filepath.ToSlash(filepath.Clean(name))) }

type info struct {
	name  string
	size  int64
	mtime time.Time
	dir   bool
}

func (i info) Name() string       { return i.name }
func (i info) Size() int64        { return i.size }
func (i info) ModTime() time.Time { return i.mtime }
func (i info) IsDir() bool        { return i.dir }
func (i info) Sys() any           { return nil }
func (i info) Mode() fs.FileMode {
	if i.dir {
		return fs.ModeDir | 0755
	}
	return 0644
}

func (d documents) Lstat(name string) (fs.FileInfo, error) {
	p := cpath(name)
	defer C.free(unsafe.Pointer(p))
	var size, mtime C.longlong
	var dir C.int
	if code := C.call_lstat(d.d, p, &size, &mtime, &dir); code != 0 {
		return nil, failure("lstat", name, code)
	}
	return info{name: filepath.Base(name), size: int64(size), mtime: time.UnixMilli(int64(mtime)), dir: dir != 0}, nil
}

// ReadDir: the callback lists one entry a line, "d <name>" for a folder and "f <name>" for a file.
func (d documents) ReadDir(name string) ([]fs.DirEntry, error) {
	p := cpath(name)
	defer C.free(unsafe.Pointer(p))
	var code C.int
	list := C.call_list(d.d, p, &code)
	if list == nil {
		return nil, failure("readdir", name, code)
	}
	text := C.GoString(list)
	C.free(unsafe.Pointer(list))
	var entries []fs.DirEntry
	for _, line := range strings.Split(text, "\n") {
		if len(line) < 3 || line[1] != ' ' {
			continue
		}
		entries = append(entries, fs.FileInfoToDirEntry(info{name: line[2:], dir: line[0] == 'd'}))
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].Name() < entries[j].Name() })
	return entries, nil
}

func (d documents) OpenFile(name string, flag int) (*os.File, error) {
	p := cpath(name)
	defer C.free(unsafe.Pointer(p))
	fd := C.call_open(d.d, p, C.int(flag))
	if fd < 0 {
		return nil, failure("open", name, fd)
	}
	return os.NewFile(uintptr(fd), name), nil
}

func (d documents) Mkdir(name string) error {
	p := cpath(name)
	defer C.free(unsafe.Pointer(p))
	if code := C.call_mkdir(d.d, p); code != 0 {
		return failure("mkdir", name, code)
	}
	return nil
}

func (d documents) Move(from, to string) error {
	f, t := cpath(from), cpath(to)
	defer C.free(unsafe.Pointer(f))
	defer C.free(unsafe.Pointer(t))
	if code := C.call_move(d.d, f, t); code != 0 {
		return failure("move", from, code)
	}
	return nil
}

func (d documents) Remove(name string) error {
	if entries, err := d.ReadDir(name); err == nil && len(entries) != 0 {
		return &fs.PathError{Op: "remove", Path: name, Err: syscall.ENOTEMPTY}
	}
	return d.RemoveAll(name)
}

func (d documents) RemoveAll(name string) error {
	p := cpath(name)
	defer C.free(unsafe.Pointer(p))
	if code := C.call_remove(d.d, p); code != 0 {
		if err := failure("remove", name, code); !errors.Is(err, fs.ErrNotExist) {
			return err
		}
	}
	return nil
}

// runCarPort runs the converter through the app. It cannot be stopped once started.
func (d documents) runCarPort(ctx context.Context, args []string, out io.Writer) error {
	for _, arg := range args {
		if strings.ContainsAny(arg, "\n\x00") {
			return fmt.Errorf("invalid converter argument")
		}
	}
	p := C.CString(strings.Join(args, "\n"))
	defer C.free(unsafe.Pointer(p))
	var output *C.char
	code := C.call_carport(d.d, p, &output)
	if output != nil {
		io.WriteString(out, C.GoString(output))
		C.free(unsafe.Pointer(output))
	}
	if code != 0 {
		return fmt.Errorf("exit status %d", int(code))
	}
	return ctx.Err()
}

func (documents) SyncDir(string) error { return nil }
func (documents) Local(string) string  { return "" }
func (documents) Close() error         { return nil }
