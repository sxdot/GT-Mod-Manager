package main

import (
	"context"
	"fmt"
	"log"
	"net/http"
	"strconv"
	"time"

	"gtmodmanager/server/internal/api"
	"gtmodmanager/server/internal/storage"
)

func configInt(key, fallback string) (int64, error) {
	value, err := strconv.ParseInt(
		env(key, fallback), 10, 64,
	)

	if err != nil || value < 0 {
		return 0, fmt.Errorf("invalid configuration: %s", key)
	}

	return value, nil
}

func registerUploads(
	mux *http.ServeMux,
	authAPI *api.AuthAPI,
) error {
	maxUpload, err := configInt(
		"MAX_UPLOAD_BYTES", "8589934592",
	)
	if err != nil {
		return err
	}

	quota, err := configInt(
		"STORAGE_QUOTA_BYTES", "26843545600",
	)
	if err != nil {
		return err
	}

	minFree, err := configInt(
		"MIN_FREE_BYTES", "8589934592",
	)
	if err != nil {
		return err
	}

	concurrent, err := configInt(
		"MAX_CONCURRENT_UPLOADS", "2",
	)
	if err != nil {
		return err
	}

	if concurrent < 1 || concurrent > 16 {
		return fmt.Errorf("invalid upload concurrency limit")
	}

	manager, err := storage.New(
		env("DATA_DIR", "/var/lib/gt-mod-repo"),
		maxUpload,
		quota,
		minFree,
		int(concurrent),
	)

	if err != nil {
		return err
	}

	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	moved, err := manager.Reconcile(ctx, authAPI.DB)
	if err != nil {
		return fmt.Errorf("reconcile upload storage: %w", err)
	}
	if moved > 0 {
		log.Printf("Quarantined %d orphaned upload files", moved)
	}

	uploads := &api.UploadAPI{
		Auth:        authAPI,
		Storage:     manager,
		AutoApprove: api.ParseUsernameList(env("AUTO_APPROVE_USERS", "")),
	}
	if len(uploads.AutoApprove) > 0 {
		log.Printf("Uploads skip moderation for %d user(s)", len(uploads.AutoApprove))
	}

	uploads.RegisterRoutes(mux)

	return nil
}
