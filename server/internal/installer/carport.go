package installer

import (
	"context"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

// CarPortProgram is the converter bundled with GT Mod Manager that turns a GT4 Revisited car mod into a
// GT3 Revisited car mod, reading the player's own Gran Turismo 3 disc for the donor cars.
const CarPortProgram = "gtcarport"

// runCarPort runs the converter with args and returns its report.
func runCarPort(ctx context.Context, opts Options, args []string, timeout time.Duration) (string, error) {
	conversion, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	log := &conversionLog{}
	var err error
	if opts.RunCarPort != nil {
		err = opts.RunCarPort(conversion, args, log)
	} else {
		var converter string
		if converter, err = carPortTool(opts); err == nil {
			cmd := exec.CommandContext(conversion, converter, args...)
			cmd.Dir = filepath.Dir(converter)
			cmd.WaitDelay = 5 * time.Second
			cmd.Stdout, cmd.Stderr = log, log
			err = cmd.Run()
		}
	}
	return strings.TrimSpace(string(log.data)), err
}

// checkCarPort reports a missing converter before any work.
func checkCarPort(opts Options) error {
	if opts.RunCarPort != nil {
		return nil
	}
	_, err := carPortTool(opts)
	return err
}

// stageLocally stages into a local temporary folder (in opts.TempDir) with stage, for a folder with no real path,
// then copies the staged mod folders into <workRel>/incoming of fsys.
func stageLocally(opts Options, fsys FileSystem, workRel string, stage func(*localFS) ([]folder, error)) ([]folder, error) {
	dir, err := os.MkdirTemp(opts.TempDir, "gtmm-convert-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	local, err := openLocalFS(dir)
	if err != nil {
		return nil, err
	}
	defer local.Close()
	folders, err := stage(local)
	if err != nil {
		return nil, err
	}
	incoming := filepath.Join(workRel, "incoming")
	if err := mkdirAll(fsys, incoming); err != nil {
		return nil, err
	}
	for i := range folders {
		from := filepath.Join(dir, "incoming", folders[i].ID)
		to := filepath.Join(incoming, folders[i].ID)
		if err := copyIn(from, fsys, to); err != nil {
			return nil, err
		}
		digest, err := fingerprint(fsys, to)
		if err != nil {
			return nil, err
		}
		if digest != folders[i].Hash {
			return nil, fmt.Errorf("the converted %s changed while it was copied", folders[i].ID)
		}
	}
	return folders, nil
}

// copyIn copies the local folder from into fsys as to.
func copyIn(from string, fsys FileSystem, to string) error {
	return filepath.WalkDir(from, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(from, path)
		if err != nil {
			return err
		}
		target := filepath.Join(to, rel)
		switch {
		case entry.IsDir():
			return fsys.Mkdir(target)
		case !entry.Type().IsRegular():
			return fmt.Errorf("%s is not a regular file", rel)
		}
		in, err := os.Open(path)
		if err != nil {
			return err
		}
		defer in.Close()
		out, err := fsys.OpenFile(target, os.O_WRONLY|os.O_CREATE|os.O_EXCL)
		if err != nil {
			return err
		}
		_, copyErr := io.Copy(out, in)
		syncErr := out.Sync()
		if closeErr := out.Close(); copyErr == nil {
			copyErr = closeErr
		}
		if copyErr == nil {
			copyErr = syncErr
		}
		return copyErr
	})
}

// carPortTool is the bundled converter, by its absolute path.
func carPortTool(opts Options) (string, error) {
	converter, err := filepath.Abs(opts.CarPort)
	if err != nil || !strings.EqualFold(strings.TrimSuffix(strings.ToLower(filepath.Base(converter)), ".exe"), CarPortProgram) {
		return "", fmt.Errorf("the %s converter bundled with GT Mod Manager is missing", CarPortProgram)
	}
	if info, err := os.Stat(converter); err != nil || !info.Mode().IsRegular() {
		return "", fmt.Errorf("the %s converter is unavailable", CarPortProgram)
	}
	return converter, nil
}

// AppDiscPrefix names a disc image the app opens for the converter: the rest is its percent-encoded document URI.
const AppDiscPrefix = "/gtmm-content/"

// discFile is a disc image the player chose, by its absolute path; game names it in the errors.
func discFile(image, game string) (string, error) {
	// On Android a disc image is a document the app opens for the converter (see converter/gtcarport.cpp).
	if strings.HasPrefix(image, AppDiscPrefix) && len(image) > len(AppDiscPrefix) && !strings.ContainsAny(image, "\n\x00") {
		return image, nil
	}
	disc, err := filepath.Abs(image)
	if err != nil || image == "" {
		return "", fmt.Errorf("choose your %s disc image", game)
	}
	if info, err := os.Stat(disc); err != nil || !info.Mode().IsRegular() {
		return "", fmt.Errorf("the %s disc image is unavailable", game)
	}
	return disc, nil
}

// carLabel is a car of a disc's database as the converter takes it.
var carLabel = regexp.MustCompile(`^[a-z0-9_]{1,40}$`)

// discCoursesSlug is the slug of a Gran Turismo 4 disc's courses for GT3 Revisited, with that disc's serial.
var discCoursesSlug = regexp.MustCompile(`^gt4-disc-courses(-[a-z0-9]{1,20})?$`)

// discCarsSlug is the slug of a set of disc cars: gt3-disc-cars or gt4-disc-cars, then the source disc's serial
// (one set per disc, so cars of several discs install side by side; without a serial, the set from before 1.0.1).
var discCarsSlug = regexp.MustCompile(`^gt[34]-disc-cars(-[a-z0-9]{1,20})?$`)

// DiscCarsFolder is the mods folder that holds the cars of the other game's disc, for the game of key:
// gt3_disc_cars_<serial> for key gt4r-gt3-disc-cars-<serial>; gt4_disc_courses_<serial> for its courses.
// GT4 SpecII Revisited's GT3 cars (key specii-gt3-disc-cars-<serial>) go in specii_gt3_disc_cars_<serial>: their donors are
// the Online Public Beta disc's cars, so they stay apart from GT4 Revisited's in the mods folder the two games share.
func DiscCarsFolder(key string) string {
	if slug, ok := strings.CutPrefix(key, "specii-"); ok {
		if !strings.HasPrefix(slug, "gt3-disc-cars") || !discCarsSlug.MatchString(slug) {
			slug = "gt3-disc-cars"
		}
		return "specii_" + strings.ReplaceAll(slug, "-", "_")
	}
	if _, slug, ok := strings.Cut(key, "-"); ok && (discCarsSlug.MatchString(slug) || discCoursesSlug.MatchString(slug)) {
		return strings.ReplaceAll(slug, "-", "_")
	}
	if strings.HasPrefix(key, "gt4r-") {
		return "gt3_disc_cars"
	}
	return "gt4_disc_cars"
}

// stageDiscCars converts the chosen cars of the other game's disc into work/incoming/<DiscCarsFolder>: Gran Turismo 3's
// for GT4 Revisited, Gran Turismo 4's for GT3 Revisited, with this game's disc for the cars they borrow from.
func stageDiscCars(ctx context.Context, opts Options, work string) ([]folder, error) {
	if err := checkCarPort(opts); err != nil {
		return nil, err
	}
	mode, from, to := "gt4-to-gt3", "Gran Turismo 4", "Gran Turismo 3"
	if strings.HasPrefix(opts.Key, "gt4r-") {
		mode, from, to = "gt3-to-gt4", "Gran Turismo 3", "Gran Turismo 4"
	}
	if slug, ok := strings.CutPrefix(opts.Key, "specii-"); ok {
		if !strings.HasPrefix(slug, "gt3-disc-cars") {
			return nil, fmt.Errorf("GT4 SpecII Revisited installs only GT3 disc cars")
		}
		mode, from, to = "gt3-to-gt4", "Gran Turismo 3", "Gran Turismo 4 Online Public Beta"
	}
	what := "car"
	if game, slug, _ := strings.Cut(opts.Key, "-"); discCoursesSlug.MatchString(slug) {
		if game != "gt3r" {
			return nil, fmt.Errorf("disc courses install into GT3 Revisited only")
		}
		mode, what = "gt4-courses", "course"
	}
	source, err := discFile(opts.OtherDisc, from)
	if err != nil {
		return nil, err
	}
	donors, err := discFile(opts.DiscImage, to)
	if err != nil {
		return nil, err
	}
	if len(opts.Cars) > 4000 {
		return nil, fmt.Errorf("too many %ss chosen", what)
	}
	seen := make(map[string]bool)
	args := []string{mode, source, donors, ""}
	for _, label := range opts.Cars {
		if label == "all" && len(opts.Cars) == 1 {
			args = append(args, label)
			break
		}
		if !carLabel.MatchString(label) {
			return nil, fmt.Errorf("invalid %s label %q", what, label)
		}
		if !seen[label] {
			seen[label] = true
			args = append(args, label)
		}
	}
	id := DiscCarsFolder(opts.Key)
	if err := os.Mkdir(filepath.Join(work, "incoming"), 0700); err != nil {
		return nil, err
	}
	output := filepath.Join(work, "incoming", id)
	args[3] = output
	summary, runErr := runCarPort(ctx, opts, args, 3*time.Hour)
	if info, err := os.Lstat(filepath.Join(output, "mod.ini")); err != nil || !info.Mode().IsRegular() {
		if runErr != nil {
			return nil, fmt.Errorf("%s failed: %w. %s", CarPortProgram, runErr, summary)
		}
		return nil, fmt.Errorf("%s converted none of the %ss. %s", CarPortProgram, what, summary)
	}
	entries, listErr := os.ReadDir(filepath.Join(output, what+"s"))
	converted := false
	for _, entry := range entries {
		if !entry.IsDir() && strings.HasSuffix(entry.Name(), ".ini") {
			converted = true
		}
	}
	if listErr != nil || !converted {
		return nil, fmt.Errorf("%s converted none of the %ss. %s", CarPortProgram, what, summary)
	}
	// (Some cars not converted still installs the rest: the report names them.)
	if summary != "" {
		if err := os.WriteFile(filepath.Join(output, "car-conversion-log.txt"), []byte(summary+"\n"), 0644); err != nil {
			return nil, fmt.Errorf("could not save the car conversion report")
		}
	}
	stage, err := openLocalFS(work)
	if err != nil {
		return nil, err
	}
	defer stage.Close()
	rel := filepath.Join("incoming", id)
	digest, err := fingerprint(stage, rel)
	if err != nil {
		return nil, err
	}
	if err := syncTree(stage, rel); err != nil {
		return nil, err
	}
	if err := syncDirectory(filepath.Join(work, "incoming")); err != nil {
		return nil, err
	}
	return []folder{{ID: id, Hash: digest}}, syncDirectory(work)
}

// portCars replaces each staged GT4 Revisited mod folder in work/incoming with its GT3 Revisited conversion.
func portCars(ctx context.Context, opts Options, work string, folders []folder) error {
	if err := checkCarPort(opts); err != nil {
		return err
	}
	if !strings.HasPrefix(opts.Key, "gt3r-") {
		return fmt.Errorf("car conversion installs into GT3 Revisited only")
	}
	disc, err := discFile(opts.DiscImage, "Gran Turismo 3")
	if err != nil {
		return err
	}
	for i := range folders {
		source := filepath.Join(work, "incoming", folders[i].ID)
		if info, err := os.Lstat(filepath.Join(source, "mod.ini")); err != nil || !info.Mode().IsRegular() {
			return fmt.Errorf("%s is not a car mod with a mod.ini", folders[i].ID)
		}
		output := filepath.Join(work, "carport-"+folders[i].ID)
		summary, err := runCarPort(ctx, opts, []string{disc, source, output}, 30*time.Minute)
		if err != nil {
			return fmt.Errorf("%s failed: %w. %s", CarPortProgram, err, summary)
		}
		if info, err := os.Lstat(filepath.Join(output, "mod.ini")); err != nil || !info.Mode().IsRegular() {
			return fmt.Errorf("%s did not produce a GT3 Revisited mod", CarPortProgram)
		}
		if summary != "" {
			report, err := os.OpenFile(filepath.Join(output, "car-conversion-log.txt"), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0644)
			if err != nil {
				return err
			}
			_, err = io.WriteString(report, summary+"\n")
			if closeErr := report.Close(); err != nil || closeErr != nil {
				return fmt.Errorf("could not save the car conversion report")
			}
		}
		if err := os.RemoveAll(source); err != nil {
			return err
		}
		if err := os.Rename(output, source); err != nil {
			return err
		}
	}
	return nil
}

// preserveDiscFiles keeps files the new conversion did not produce. Both trees are
// inside the locked, verified installer transaction; live files are never modified.
func preserveDiscFiles(ctx context.Context, fsys FileSystem, source, destination string) error {
	entries, err := fsys.ReadDir(source)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if err := ctx.Err(); err != nil {
			return err
		}
		from, to := filepath.Join(source, entry.Name()), filepath.Join(destination, entry.Name())
		info, err := fsys.Lstat(from)
		if err != nil {
			return err
		}
		existing, statErr := fsys.Lstat(to)
		if statErr != nil && !os.IsNotExist(statErr) {
			return statErr
		}
		if info.IsDir() {
			if statErr != nil {
				if err := fsys.Mkdir(to); err != nil {
					return err
				}
			} else if !existing.IsDir() {
				return fmt.Errorf("incompatible disc car path: %s", to)
			}
			if err := preserveDiscFiles(ctx, fsys, from, to); err != nil {
				return err
			}
		} else {
			if !info.Mode().IsRegular() {
				return fmt.Errorf("unsupported disc car file: %s", from)
			}
			if statErr == nil {
				continue
			}
			if err := preserveDiscFile(fsys, from, to); err != nil {
				return err
			}
		}
	}
	return nil
}

func preserveDiscFile(fsys FileSystem, from, to string) error {
	// A local transaction is on the same filesystem. Link unchanged files instead
	// of rewriting potentially large car models; rollback still owns its own names.
	if source, target := fsys.Local(from), fsys.Local(to); source != "" && target != "" {
		if err := os.Link(source, target); err == nil {
			return nil
		}
	}
	in, err := fsys.OpenFile(from, os.O_RDONLY)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := fsys.OpenFile(to, os.O_WRONLY|os.O_CREATE|os.O_EXCL)
	if err != nil {
		return err
	}
	_, copyErr := io.Copy(out, in)
	if copyErr == nil {
		copyErr = out.Sync()
	}
	closeErr := out.Close()
	if copyErr != nil {
		return copyErr
	}
	return closeErr
}
