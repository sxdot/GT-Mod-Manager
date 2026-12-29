package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"strings"

	"gtmodmanager/server/internal/installer"
)

func main() {
	var opts installer.Options
	flag.StringVar(&opts.Command, "operation", "list", "list, install, rollback, uninstall, remove-cars, rename, edit, or extract-update")
	flag.StringVar(&opts.ModsDir, "mods", "", "existing game mods directory")
	flag.StringVar(&opts.Key, "key", "", "game and catalog slug")
	flag.StringVar(&opts.Game, "game", "", "the game whose mods folder it is, when that is not the key's (specii for a gt4r mod)")
	flag.StringVar(&opts.Version, "version", "", "release version")
	flag.StringVar(&opts.Archive, "archive", "", "downloaded ZIP archive")
	flag.StringVar(&opts.SHA256, "sha256", "", "expected archive checksum")
	flag.BoolVar(&opts.AllowOverlaps, "allow-overlaps", false, "allow overriding the same game assets as other mods")
	flag.StringVar(&opts.Converter, "pcsx2-converter", "", "trusted gt3tool or gt4tool executable for a PCSX2 pack")
	flag.StringVar(&opts.CarPort, "car-port", "", "bundled gtcarport executable: install a GT4 Revisited car mod into GT3 Revisited")
	flag.StringVar(&opts.DiscImage, "disc", "", "matching local game disc image")
	flag.StringVar(&opts.TextureDumps, "dumps", "", "optional local PCSX2 dumps directory")
	flag.BoolVar(&opts.DiscCars, "disc-cars", false, "install: cars of the other game's disc (-other-disc), converted by -car-port")
	flag.StringVar(&opts.OtherDisc, "other-disc", "", "disc-cars: the other game's disc image (Gran Turismo 3 for GT4 Revisited, 4 for GT3 Revisited)")
	cars := flag.String("cars", "", "disc-cars: comma-separated car labels (course labels for a disc-courses key) of the other disc, or all; remove-cars: the car file names (cars/<name>.ini) to remove")
	flag.StringVar(&opts.Name, "name", "", "rename: the disc set's new folder name")
	flag.StringVar(&opts.Folder, "folder", "", "edit: the mod's folder name")
	flag.StringVar(&opts.File, "file", "", "edit: the car file in the mod (cars/<label>.ini)")
	flag.StringVar(&opts.Source, "source", "", "edit: a file with the car file's new contents")
	dest := flag.String("dest", "", "extract-update: the new folder to unpack a GT Mod Manager release ZIP into")
	flag.Parse()
	for _, label := range strings.Split(*cars, ",") {
		if label = strings.TrimSpace(label); label != "" {
			opts.Cars = append(opts.Cars, label)
		}
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	if opts.Command == "extract-update" {
		if err := installer.ExtractUpdate(ctx, opts.Archive, opts.SHA256, *dest); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return
	}
	result, err := installer.Run(ctx, opts)
	if err == nil || errors.Is(err, installer.ErrOverlap) {
		if err := json.NewEncoder(os.Stdout).Encode(result); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		if errors.Is(err, installer.ErrOverlap) {
			os.Exit(2)
		}
		os.Exit(1)
	}
}
