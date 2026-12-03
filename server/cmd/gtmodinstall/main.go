package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/signal"

	"gtmodmanager/server/internal/installer"
)

func main() {
	var opts installer.Options
	flag.StringVar(&opts.Command, "operation", "list", "list, install, rollback, or uninstall")
	flag.StringVar(&opts.ModsDir, "mods", "", "existing game mods directory")
	flag.StringVar(&opts.Key, "key", "", "game and catalog slug")
	flag.StringVar(&opts.Version, "version", "", "release version")
	flag.StringVar(&opts.Archive, "archive", "", "downloaded ZIP archive")
	flag.StringVar(&opts.SHA256, "sha256", "", "expected archive checksum")
	flag.BoolVar(&opts.AllowOverlaps, "allow-overlaps", false, "allow overriding the same game assets as other mods")
	flag.Parse()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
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
