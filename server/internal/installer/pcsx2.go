package installer

import (
	"archive/zip"
	"context"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"gtmodmanager/server/internal/archive"
	"gtmodmanager/server/internal/pcsx2"
)

// bundledConverter reports whether a PCSX2 pack is converted by GT Mod Manager's own converter (gtcarport).
func bundledConverter(opts Options) bool {
	return opts.Converter != "" && strings.EqualFold(strings.TrimSuffix(strings.ToLower(filepath.Base(opts.Converter)), ".exe"), CarPortProgram)
}

func importPCSX2(ctx context.Context, reader *zip.ReadCloser, opts Options, work string) ([]folder, error) {
	pack, err := pcsx2.Inspect(reader.File)
	if err != nil {
		return nil, err
	}
	program, command := "gt3tool", "tex-pcsx2"
	if strings.HasPrefix(opts.Key, "gt4r-") {
		program, command = "gt4tool", "pcsx2-pack"
	}
	// The converter: GT Mod Manager's own (gtcarport, which converts packs as gt3tool and gt4tool do; on Android the
	// app runs it), else the game's gt3tool or gt4tool the player chose.
	bundled := bundledConverter(opts)
	if bundled && opts.RunCarPort == nil {
		opts.CarPort = opts.Converter // the program beside the installer (on Android the app runs it: RunCarPort)
	}
	var converter string
	if bundled {
		if err := checkCarPort(opts); err != nil {
			return nil, err
		}
		program = CarPortProgram
	} else {
		converter, err = filepath.Abs(opts.Converter)
		if err != nil || !strings.EqualFold(strings.TrimSuffix(strings.ToLower(filepath.Base(converter)), ".exe"), program) {
			return nil, fmt.Errorf("select the %s executable from your game installation", program)
		}
		info, err := os.Stat(converter)
		if err != nil || !info.Mode().IsRegular() {
			return nil, fmt.Errorf("converter executable is unavailable")
		}
	}
	disc, err := discFile(opts.DiscImage, "matching game")
	if err != nil {
		return nil, err
	}
	stage, err := openLocalFS(work)
	if err != nil {
		return nil, err
	}
	defer stage.Close()
	for _, file := range reader.File {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if file.FileInfo().IsDir() || !strings.HasPrefix(file.Name, pack.Root) || ignored(file.Name) {
			continue
		}
		rel := strings.TrimPrefix(file.Name, pack.Root)
		if !strings.EqualFold(filepath.Ext(rel), ".png") ||
			(!strings.HasPrefix(rel, "replacements/") && !strings.HasPrefix(rel, "dumps/")) {
			continue
		}
		if err := extractEntry(stage, filepath.Join("pcsx2-pack", filepath.FromSlash(rel)), file); err != nil {
			return nil, err
		}
	}
	if !pack.IncludesDumps && opts.TextureDumps != "" {
		if err := copyTextureDumps(ctx, stage, opts.TextureDumps); err != nil {
			return nil, err
		}
	}

	id := folderID("pcsx2_" + opts.Key[5:])
	output := filepath.Join(work, "incoming", id)
	if err := os.MkdirAll(output, 0755); err != nil {
		return nil, err
	}

	args := []string{command, disc, filepath.Join(work, "pcsx2-pack"), output}
	log := &conversionLog{}
	if bundled {
		report, err := runCarPort(ctx, opts, args, 60*time.Minute)
		log.data = []byte(report)
		if err != nil {
			return nil, fmt.Errorf("the conversion failed: %w. %s", err, report)
		}
	} else {
		conversion, cancel := context.WithTimeout(ctx, 30*time.Minute)
		defer cancel()
		cmd := exec.CommandContext(conversion, converter, args...)
		cmd.Dir = filepath.Dir(converter)
		cmd.WaitDelay = 5 * time.Second
		cmd.Stdout, cmd.Stderr = log, log
		if err := cmd.Run(); err != nil {
			return nil, fmt.Errorf("%s failed: %w. %s", program, err, strings.TrimSpace(string(log.data)))
		}
	}

	info, err := os.Lstat(filepath.Join(output, "mod.ini"))
	if err != nil || !info.Mode().IsRegular() {
		return nil, fmt.Errorf("%s did not produce a Revisited mod", program)
	}
	if summary := strings.TrimSpace(string(log.data)); summary != "" {
		report, err := stage.OpenFile(filepath.Join("incoming", id, "pcsx2-import-log.txt"), os.O_WRONLY|os.O_CREATE|os.O_EXCL)
		if err != nil {
			return nil, err
		}
		_, err = io.WriteString(report, summary+"\n")
		closeErr := report.Close()
		if err != nil || closeErr != nil {
			return nil, fmt.Errorf("could not save the PCSX2 import report")
		}
	}
	if err := stage.RemoveAll("pcsx2-pack"); err != nil {
		return nil, err
	}
	if err := verifyConvertedTextures(output); err != nil {
		return nil, err
	}
	rel := filepath.Join("incoming", id)
	hash, err := fingerprint(stage, rel)
	if err != nil {
		return nil, err
	}
	if err := syncTree(stage, rel); err != nil {
		return nil, err
	}
	if err := syncDirectory(filepath.Dir(output)); err != nil {
		return nil, err
	}
	return []folder{{ID: id, Hash: hash}}, syncDirectory(work)
}

func copyTextureDumps(ctx context.Context, stage *localFS, source string) error {
	info, err := os.Stat(source)
	if err != nil || !info.IsDir() {
		return fmt.Errorf("choose the local PCSX2 dumps folder")
	}
	root, err := filepath.EvalSymlinks(source)
	if err != nil {
		return err
	}
	var count int
	var total int64
	return filepath.WalkDir(root, func(name string, item fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if !item.Type().IsRegular() || !strings.EqualFold(filepath.Ext(name), ".png") {
			return nil
		}
		rel, err := filepath.Rel(root, name)
		if err != nil {
			return err
		}
		info, err := item.Info()
		if err != nil {
			return err
		}
		count++
		if count > archive.MaxEntries || info.Size() > int64(archive.MaxExpandedBytes)-total {
			return fmt.Errorf("local texture dumps exceed the pack limits")
		}
		total += info.Size()
		destination := filepath.Join("pcsx2-pack", "dumps", rel)
		if err := mkdirAll(stage, filepath.Dir(destination)); err != nil {
			return err
		}
		original, err := os.Open(name)
		if err != nil {
			return err
		}
		defer original.Close()
		copy, err := stage.OpenFile(destination, os.O_WRONLY|os.O_CREATE|os.O_EXCL)
		if err != nil {
			return err
		}
		n, err := io.Copy(copy, io.LimitReader(original, info.Size()+1))
		closeErr := copy.Close()
		if err != nil || closeErr != nil || n != info.Size() {
			return fmt.Errorf("could not stage PCSX2 dump %s", rel)
		}
		return nil
	})
}

func verifyConvertedTextures(root string) error {
	var count, textures int
	var total int64
	err := filepath.WalkDir(root, func(name string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		if !entry.Type().IsRegular() {
			return fmt.Errorf("converter produced an unsupported file type")
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		count++
		if count > archive.MaxEntries || info.Size() > int64(archive.MaxExpandedBytes)-total {
			return fmt.Errorf("converted texture pack exceeds size limits")
		}
		total += info.Size()
		file, err := os.OpenFile(name, os.O_RDWR, 0)
		if err != nil {
			return err
		}
		syncErr := file.Sync()
		closeErr := file.Close()
		if syncErr != nil {
			return syncErr
		}
		if closeErr != nil {
			return closeErr
		}
		rel, err := filepath.Rel(root, name)
		if err != nil {
			return err
		}
		if strings.HasPrefix(filepath.ToSlash(rel), "textures/") && strings.EqualFold(filepath.Ext(name), ".png") {
			textures++
		}
		return nil
	})
	if err == nil && textures == 0 {
		return fmt.Errorf("the converter found no matching textures. Check your disc image and PCSX2 dumps")
	}
	return err
}

type conversionLog struct {
	mu   sync.Mutex
	data []byte
}

func (log *conversionLog) Write(data []byte) (int, error) {
	log.mu.Lock()
	defer log.mu.Unlock()
	log.data = append(log.data, data[:min(len(data), 8192-len(log.data))]...)
	return len(data), nil
}
