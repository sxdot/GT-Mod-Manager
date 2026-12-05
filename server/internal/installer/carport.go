package installer

import (
	"context"
	"fmt"
	"io"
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

// discFile is a disc image the player chose, by its absolute path; game names it in the errors.
func discFile(image, game string) (string, error) {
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

// DiscCarsFolder is the mods folder that holds the cars of the other game's disc, for the game of key.
func DiscCarsFolder(key string) string {
	if strings.HasPrefix(key, "gt4r-") {
		return "gt3_disc_cars"
	}
	return "gt4_disc_cars"
}

// stageDiscCars converts the chosen cars of the other game's disc into work/incoming/<DiscCarsFolder>: Gran Turismo 3's
// for GT4 Revisited, Gran Turismo 4's for GT3 Revisited, with this game's disc for the cars they borrow from.
func stageDiscCars(ctx context.Context, opts Options, work string) ([]folder, error) {
	converter, err := carPortTool(opts)
	if err != nil {
		return nil, err
	}
	mode, from, to := "gt4-to-gt3", "Gran Turismo 4", "Gran Turismo 3"
	if strings.HasPrefix(opts.Key, "gt4r-") {
		mode, from, to = "gt3-to-gt4", "Gran Turismo 3", "Gran Turismo 4"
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
		return nil, fmt.Errorf("too many cars chosen")
	}
	seen := make(map[string]bool)
	args := []string{mode, source, donors, ""}
	for _, label := range opts.Cars {
		if label == "all" && len(opts.Cars) == 1 {
			args = append(args, label)
			break
		}
		if !carLabel.MatchString(label) {
			return nil, fmt.Errorf("invalid car label %q", label)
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
	conversion, cancel := context.WithTimeout(ctx, 3*time.Hour)
	defer cancel()
	cmd := exec.CommandContext(conversion, converter, args...)
	cmd.Dir = filepath.Dir(converter)
	cmd.WaitDelay = 5 * time.Second
	log := &conversionLog{}
	cmd.Stdout, cmd.Stderr = log, log
	runErr := cmd.Run()
	summary := strings.TrimSpace(string(log.data))
	if info, err := os.Lstat(filepath.Join(output, "mod.ini")); err != nil || !info.Mode().IsRegular() {
		if runErr != nil {
			return nil, fmt.Errorf("%s failed: %w. %s", CarPortProgram, runErr, summary)
		}
		return nil, fmt.Errorf("%s converted none of the cars. %s", CarPortProgram, summary)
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
	converter, err := carPortTool(opts)
	if err != nil {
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
		conversion, cancel := context.WithTimeout(ctx, 30*time.Minute)
		cmd := exec.CommandContext(conversion, converter, disc, source, output)
		cmd.Dir = filepath.Dir(converter)
		cmd.WaitDelay = 5 * time.Second
		log := &conversionLog{}
		cmd.Stdout, cmd.Stderr = log, log
		err := cmd.Run()
		cancel()
		summary := strings.TrimSpace(string(log.data))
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
