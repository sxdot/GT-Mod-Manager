package installer

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// CarPortProgram is the converter bundled with GT Mod Manager that turns a GT4 Revisited car mod into a
// GT3 Revisited car mod, reading the player's own Gran Turismo 3 disc for the donor cars.
const CarPortProgram = "gtcarport"

// portCars replaces each staged GT4 Revisited mod folder in work/incoming with its GT3 Revisited conversion.
func portCars(ctx context.Context, opts Options, work string, folders []folder) error {
	converter, err := filepath.Abs(opts.CarPort)
	if err != nil || !strings.EqualFold(strings.TrimSuffix(strings.ToLower(filepath.Base(converter)), ".exe"), CarPortProgram) {
		return fmt.Errorf("the %s converter bundled with GT Mod Manager is missing", CarPortProgram)
	}
	if info, err := os.Stat(converter); err != nil || !info.Mode().IsRegular() {
		return fmt.Errorf("the %s converter is unavailable", CarPortProgram)
	}
	if !strings.HasPrefix(opts.Key, "gt3r-") {
		return fmt.Errorf("car conversion installs into GT3 Revisited only")
	}
	disc, err := filepath.Abs(opts.DiscImage)
	if err != nil || opts.DiscImage == "" {
		return fmt.Errorf("choose your Gran Turismo 3 disc image")
	}
	if info, err := os.Stat(disc); err != nil || !info.Mode().IsRegular() {
		return fmt.Errorf("the Gran Turismo 3 disc image is unavailable")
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
