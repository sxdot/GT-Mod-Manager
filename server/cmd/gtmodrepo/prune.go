package main

import (
	"context"
	"database/sql"
	"fmt"

	"gtmodmanager/server/internal/api"
)

// pruneCarVersions deletes every car mod's versions older than its newest
// approved one. Without --apply it only lists them.
func pruneCarVersions(db *sql.DB, dataDir string, args []string) error {
	apply := len(args) == 1 && args[0] == "--apply"
	if len(args) > 1 || (len(args) == 1 && !apply) {
		return fmt.Errorf("usage: gtmodrepo prune-car-versions [--apply]")
	}
	mods, err := api.PruneAllOldCarVersions(context.Background(), db, dataDir, apply)
	var versions int
	var bytes int64
	for _, m := range mods {
		fmt.Printf("%6d %-4s %3d old  %8.1f MiB  %s\n", m.ID, m.Game, m.Versions, float64(m.Bytes)/(1<<20), m.Name)
		versions += m.Versions
		bytes += m.Bytes
	}
	verb := "would be deleted (run with --apply to delete them)"
	if err != nil {
		verb = "listed; it stopped early, run it again to finish"
	} else if apply {
		verb = "deleted"
	}
	fmt.Printf("%d old versions of %d car mods, %.1f MiB, %s\n", versions, len(mods), float64(bytes)/(1<<20), verb)
	return err
}
