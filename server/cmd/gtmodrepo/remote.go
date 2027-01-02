package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"database/sql"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"slices"
	"strconv"
	"syscall"

	"gtmodmanager/server/internal/api"
	"gtmodmanager/server/internal/database"
	"gtmodmanager/server/internal/storage"
)

// bucketPrefixes begin the names of each bucket's settings. The database knows the buckets by their place here.
var bucketPrefixes = []string{"R2_", "R2_2_", "R2_3_"}

// openR2 opens the buckets that are set up: none, the first, the first two and so on.
func openR2() (storage.Buckets, error) {
	var buckets storage.Buckets
	for i, prefix := range bucketPrefixes {
		remote, err := storage.NewR2(os.Getenv(prefix+"ENDPOINT"), os.Getenv(prefix+"BUCKET"), os.Getenv(prefix+"ACCESS_KEY_ID"), os.Getenv(prefix+"SECRET_ACCESS_KEY"))
		if err != nil {
			return nil, fmt.Errorf("bucket %d (%s*): %w", i+1, prefix, err)
		}
		if remote == nil {
			continue
		}
		if len(buckets) != i {
			return nil, fmt.Errorf("bucket %d is set up, but not the one before it", i+1)
		}
		buckets = append(buckets, remote)
	}
	return buckets, nil
}

// bucketLimits gives how many bytes each bucket may hold.
func bucketLimits(buckets storage.Buckets) ([]int64, error) {
	var limits []int64
	for i := range buckets {
		name := bucketPrefixes[i] + "MAX_BYTES"
		limit, err := strconv.ParseInt(env(name, "9500000000"), 10, 64)
		if err != nil || limit < 0 {
			return nil, errors.New("invalid " + name)
		}
		limits = append(limits, limit)
	}
	return limits, nil
}

// uploadBucket gives the number of the bucket that new archives go to by themselves, or 0 when they stay on the disk.
func uploadBucket(buckets storage.Buckets) (int, error) {
	text := os.Getenv("R2_UPLOAD_BUCKET")
	if text == "" {
		return 0, nil
	}
	n, err := strconv.Atoi(text)
	if err != nil || n < 1 || n > len(buckets) {
		return 0, errors.New("invalid R2_UPLOAD_BUCKET")
	}
	return n, nil
}

// onlyBucket leaves room in just one bucket (0: in all).
func onlyBucket(limits []int64, bucket int) []int64 {
	limits = slices.Clone(limits)
	for i := range limits {
		if bucket > 0 && i != bucket-1 {
			limits[i] = 0
		}
	}
	return limits
}

// remoteCommand runs check-r2, move-to-r2, move-from-r2 and balance-r2. The server may run meanwhile.
func remoteCommand(db *sql.DB, dataDir, name string, args []string) error {
	flags := flag.NewFlagSet(name, flag.ContinueOnError)
	apply := flags.Bool("apply", false, "move the archives; without it they are only listed")
	count := flags.Int("count", 0, "move at most this many archives (0: all)")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if flags.NArg() > 0 || *count < 0 {
		return fmt.Errorf("usage: gtmodrepo %s [--apply] [--count N]", name)
	}
	remotes, err := openR2()
	if err != nil {
		return err
	}
	if len(remotes) == 0 {
		return errors.New("R2 is not set up: R2_ENDPOINT, R2_BUCKET, R2_ACCESS_KEY_ID, R2_SECRET_ACCESS_KEY")
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if name == "check-r2" {
		for i, remote := range remotes {
			fmt.Printf("Bucket %d: ", i+1)
			if err := checkR2(ctx, remote); err != nil {
				return err
			}
		}
		return nil
	}

	limits, err := bucketLimits(remotes)
	if err != nil {
		return err
	}
	uploads, err := uploadBucket(remotes)
	if err != nil {
		return err
	}
	if *apply {
		lock, err := api.LockMoves(dataDir)
		if err != nil {
			return err
		}
		defer lock.Close()
	}
	var archives []database.RemoteArchive
	move := api.MoveFromRemote
	if name == "balance-r2" {
		if *count > 0 {
			return errors.New("balance-r2 takes no --count")
		}
		if *apply {
			if err := api.FinishMoves(ctx, db, dataDir); err != nil {
				return err
			}
		}
		out, in, err := api.BalanceRemotes(ctx, db, limits)
		if err != nil {
			return err
		}
		fmt.Println("Back to the disk:")
		if err := moveAll(ctx, db, dataDir, remotes, api.MoveFromRemote, out, *apply); err != nil {
			return err
		}
		fmt.Println("To R2:")
		return moveAll(ctx, db, dataDir, remotes, api.MoveToRemote, in, *apply)
	}
	if name == "move-to-r2" {
		if *apply {
			if err := api.FinishMoves(ctx, db, dataDir); err != nil {
				return err
			}
		}
		var used []int64
		if archives, used, err = api.ChooseRemotes(ctx, db, onlyBucket(limits, uploads)); err != nil {
			return err
		}
		for i, limit := range limits {
			fmt.Printf("In bucket %d: %.2f of %.2f GB\n", i+1, float64(used[i])/1e9, float64(limit)/1e9)
		}
		move = api.MoveToRemote
	} else if archives, err = database.MovedArchives(ctx, db); err != nil {
		return err
	}
	if *count > 0 && len(archives) > *count {
		archives = archives[:*count]
	}
	return moveAll(ctx, db, dataDir, remotes, move, archives, *apply)
}

type moveFunc func(context.Context, *sql.DB, string, storage.Buckets, database.RemoteArchive) error

func moveAll(ctx context.Context, db *sql.DB, dataDir string, remotes storage.Buckets, move moveFunc, archives []database.RemoteArchive, apply bool) error {
	var done int
	var total int64
	for _, a := range archives {
		if apply {
			if err := move(ctx, db, dataDir, remotes, a); err != nil {
				fmt.Printf("%d archives moved, %.2f GB; it stopped early, run it again to go on\n", done, float64(total)/1e9)
				return fmt.Errorf("%s %s: %w", a.Name, a.Version, err)
			}
		}
		done++
		total += a.Size
		fmt.Printf("%6d %-4s bucket %d %5d addresses %9.1f MB  %s %s\n", a.VersionID, a.Game, a.Bucket, a.Addresses, float64(a.Size)/1e6, a.Name, a.Version)
	}
	verb := "would be moved (run with --apply to move them)"
	if apply {
		verb = "moved"
	}
	fmt.Printf("%d archives, %.2f GB, %s\n", done, float64(total)/1e9, verb)
	return nil
}

// checkR2 stores a small object, reads it back and deletes it.
func checkR2(ctx context.Context, remote *storage.R2) error {
	const key = "mods/connection-check"
	data := make([]byte, 1024)
	rand.Read(data)
	if err := remote.Put(ctx, key, bytes.NewReader(data), int64(len(data))); err != nil {
		return err
	}
	res, err := remote.Get(ctx, key, "")
	if err == nil {
		var got []byte
		got, err = io.ReadAll(res.Body)
		res.Body.Close()
		if err == nil && !bytes.Equal(got, data) {
			err = errors.New("R2 gave back something else than was stored")
		}
	}
	if err = errors.Join(err, remote.Delete(ctx, key)); err == nil {
		fmt.Println("it works: stored, read and deleted a test object")
	}
	return err
}
