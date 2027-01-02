package main

import (
	"context"
	"encoding/json"
	"gtmodmanager/server/internal/analytics"
	"gtmodmanager/server/internal/api"
	"gtmodmanager/server/internal/database"
	"gtmodmanager/server/internal/discord"
	"gtmodmanager/server/internal/web"
	"log"
	_ "modernc.org/sqlite"
	"net/http"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"
	_ "time/tzdata"
)

func env(key, fallback string) string {
	if value := os.Getenv(key); value != "" {
		return value
	}
	return fallback
}

func main() {
	addr := env("LISTEN_ADDR", "127.0.0.1:8090")
	dbPath := env("DATABASE_PATH",
		"/var/lib/gt-mod-repo/database/repository.db")

	db, err := database.Open(dbPath)
	if err != nil {
		log.Fatal(err)
	}
	defer db.Close()

	db.SetMaxOpenConns(1)

	if err := db.Ping(); err != nil {
		log.Fatal(err)
	}

	schema := `
	PRAGMA journal_mode=WAL;
	PRAGMA foreign_keys=ON;
	PRAGMA busy_timeout=5000;

	CREATE TABLE IF NOT EXISTS users (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		username TEXT NOT NULL COLLATE NOCASE UNIQUE,
		email TEXT NOT NULL COLLATE NOCASE UNIQUE,
		password_hash TEXT NOT NULL,
		role TEXT NOT NULL DEFAULT 'contributor'
			CHECK(role IN ('contributor', 'admin')),
		created_at DATETIME DEFAULT CURRENT_TIMESTAMP
	);

	CREATE TABLE IF NOT EXISTS mods (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		user_id INTEGER NOT NULL REFERENCES users(id),
		name TEXT NOT NULL,
		slug TEXT NOT NULL,
		description TEXT NOT NULL DEFAULT '',
		game TEXT NOT NULL CHECK(game IN ('gt3r', 'gt4r')),
		category TEXT NOT NULL,
		status TEXT NOT NULL DEFAULT 'pending'
			CHECK(status IN ('pending', 'approved', 'rejected')),
		created_at DATETIME DEFAULT CURRENT_TIMESTAMP,
		updated_at DATETIME DEFAULT CURRENT_TIMESTAMP,
		UNIQUE(game, slug)
	);

	CREATE TABLE IF NOT EXISTS mod_versions (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		mod_id INTEGER NOT NULL REFERENCES mods(id),
		version TEXT NOT NULL,
		filename TEXT NOT NULL,
		storage_path TEXT NOT NULL UNIQUE,
		size_bytes INTEGER NOT NULL CHECK(size_bytes >= 0),
		sha256 TEXT NOT NULL,
		changelog TEXT NOT NULL DEFAULT '',
		downloads INTEGER NOT NULL DEFAULT 0,
		status TEXT NOT NULL DEFAULT 'pending'
			CHECK(status IN ('pending', 'approved', 'rejected')),
		created_at DATETIME DEFAULT CURRENT_TIMESTAMP,
		UNIQUE(mod_id, version)
	);

	CREATE TABLE IF NOT EXISTS sessions (
		token_hash TEXT PRIMARY KEY,
		user_id INTEGER NOT NULL REFERENCES users(id),
		expires_at DATETIME NOT NULL
	);

	CREATE TABLE IF NOT EXISTS moderation_decisions (
		version_id INTEGER PRIMARY KEY REFERENCES mod_versions(id),
		admin_id INTEGER NOT NULL REFERENCES users(id),
		decision TEXT NOT NULL CHECK(decision IN ('approved', 'rejected')),
		decided_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
	);

	CREATE INDEX IF NOT EXISTS idx_versions_pending ON mod_versions(id)
		WHERE status = 'pending';

	CREATE INDEX IF NOT EXISTS idx_mods_game
		ON mods(game, status);

	CREATE INDEX IF NOT EXISTS idx_versions_mod
		ON mod_versions(mod_id, status);
	`

	if _, err := db.Exec(schema + database.VersionPresentationSchema + database.ModerationFeedbackSchema + database.PCSX2Schema + database.RacesSchema + analytics.Schema + database.CMSSchema + database.RaceDiscordSchema + database.CarPackagesSchema + database.ModFoldersSchema + database.RemoteArchivesSchema + database.SpecIITimesSchema); err != nil {
		log.Fatal("Database initialization failed: ", err)
	}
	if err := analytics.MigrateDownloadClicks(context.Background(), db); err != nil {
		log.Fatal("Download clicks migration failed: ", err)
	}
	if err := database.MigrateModDownloads(context.Background(), db); err != nil {
		log.Fatal("Mod download counters migration failed: ", err)
	}
	if err := database.MigrateUsers(context.Background(), db); err != nil {
		log.Fatal("Users table migration failed: ", err)
	}
	if err := database.MigrateRaces(context.Background(), db); err != nil {
		log.Fatal("Race table migration failed: ", err)
	}
	if err := database.MigrateSpecIITimes(context.Background(), db); err != nil {
		log.Fatal("SpecII times migration failed: ", err)
	}
	if err := database.MigrateRemoteArchives(context.Background(), db); err != nil {
		log.Fatal("R2 archives migration failed: ", err)
	}
	if len(os.Args) > 1 {
		switch os.Args[1] {
		case "create-admin":
			if err := createAdmin(db, os.Args[2:]); err != nil {
				log.Fatal(err)
			}
			return

		case "set-password":
			if err := setPassword(db, os.Args[2:]); err != nil {
				log.Fatal(err)
			}
			return

		case "set-moderator":
			if err := setModerator(db, os.Args[2:]); err != nil {
				log.Fatal(err)
			}
			return

		case "prune-car-versions":
			if err := pruneCarVersions(db, env("DATA_DIR", "/var/lib/gt-mod-repo"), os.Args[2:]); err != nil {
				log.Fatal(err)
			}
			return

		case "check-r2", "move-to-r2", "move-from-r2", "balance-r2":
			if err := remoteCommand(db, env("DATA_DIR", "/var/lib/gt-mod-repo"), os.Args[1], os.Args[2:]); err != nil {
				log.Fatal(err)
			}
			return

		default:
			log.Fatal("Unknown command: ", os.Args[1])
		}
	}
	mux := http.NewServeMux()
	authAPI, err := api.NewAuthAPI(
		db,
		env("PUBLIC_URL", "https://www.gtmods.site"),
	)

	if err != nil {
		log.Fatal("Authentication initialization failed: ", err)
	}

	if err := web.RegisterGameRoutes(mux, os.Getenv("GT3_WEB_DIR")); err != nil {
		log.Fatal("GT3 web initialization failed: ", err)
	}

	authAPI.RegisterRoutes(mux)
	downloads := &api.DownloadAPI{Auth: authAPI, DB: db, DataDir: env("DATA_DIR", "/var/lib/gt-mod-repo")}
	if downloads.Remotes, err = openR2(); err != nil {
		log.Fatal("R2 initialization failed: ", err)
	}
	if len(downloads.Remotes) > 0 {
		go api.RemoveDeletedRemotes(context.Background(), db, downloads.Remotes, time.Minute)
		log.Printf("Archives in R2 enabled, %d bucket(s)", len(downloads.Remotes))
		limits, err := bucketLimits(downloads.Remotes)
		if err != nil {
			log.Fatal("R2 initialization failed: ", err)
		}
		bucket, err := uploadBucket(downloads.Remotes)
		if err != nil {
			log.Fatal("R2 initialization failed: ", err)
		}
		if bucket > 0 {
			mover := &api.UploadMover{DB: db, DataDir: downloads.DataDir, Remotes: downloads.Remotes, Limits: onlyBucket(limits, bucket)}
			go mover.Run(context.Background(), time.Minute)
			log.Printf("New archives go to R2 bucket %d", bucket)
		}
	}
	downloads.RegisterRoutes(mux)
	(&api.RatingAPI{Auth: authAPI}).RegisterRoutes(mux)
	packages := &api.CarPackageAPI{DB: db, DataDir: downloads.DataDir, Remotes: downloads.Remotes}
	packages.RegisterRoutes(mux)
	go packages.Run(context.Background(), 2*time.Minute)
	moderation := &api.ModerationAPI{Auth: authAPI, Downloads: downloads}
	moderation.RegisterRoutes(mux)
	retention, _ := strconv.Atoi(env("ANALYTICS_RETENTION_DAYS", "365"))
	recorder := analytics.NewRecorder(db, env("ANALYTICS_GEOIP", "ip-api") == "ip-api", retention)
	go recorder.Run(context.Background())
	analyticsAPI := &api.AnalyticsAPI{Auth: authAPI}
	analyticsAPI.RegisterRoutes(mux)
	cmsAPI := &api.CMSAPI{Auth: authAPI, DataDir: downloads.DataDir}
	cmsAPI.RegisterRoutes(mux)
	(&api.SpecIITimesAPI{Auth: authAPI, Key: os.Getenv("SPECII_SCORES_KEY"), BuildKeys: api.SpecIIBuildKeys(os.Getenv("SPECII_BUILD_KEYS"))}).RegisterRoutes(mux)
	races := &api.RaceAPI{Auth: authAPI}
	races.RegisterRoutes(mux)

	if token := os.Getenv("DISCORD_BOT_TOKEN"); token != "" {
		var leads []time.Duration
		for _, raw := range strings.Split(env("RACE_REMINDER_LEAD", "1h"), ",") {
			lead, err := time.ParseDuration(strings.TrimSpace(raw))
			if err != nil || lead <= 0 {
				log.Fatal("Invalid RACE_REMINDER_LEAD entry: ", raw)
			}
			if !slices.Contains(leads, lead) {
				leads = append(leads, lead)
			}
		}
		slices.Sort(leads)
		guild := os.Getenv("DISCORD_GUILD_ID")
		if guild == "" {
			log.Fatal("DISCORD_GUILD_ID is required with DISCORD_BOT_TOKEN")
		}
		reminder := &discord.Reminder{DB: db, Token: token, GuildID: guild,
			ChannelID: os.Getenv("DISCORD_REMINDER_CHANNEL_ID"), Leads: leads,
			PublicURL: authAPI.PublicURL}
		reminder.AnnounceChannelID = os.Getenv("DISCORD_ANNOUNCE_CHANNEL_ID")
		reminder.AnnounceRoleID = os.Getenv("DISCORD_ANNOUNCE_ROLE_ID")
		races.DiscordEnabled = reminder.AnnounceChannelID != ""
		cmsAPI.DiscordEnabled = races.DiscordEnabled
		go reminder.Run(context.Background())
		log.Printf("Discord race reminders enabled (%v before start)", leads)
	}

	if env("ENABLE_UPLOADS", "false") == "true" {
		if err := registerUploads(mux, authAPI); err != nil {
			log.Fatal("Upload initialization failed: ", err)
		}
		log.Println("Mod uploads enabled")
	}
	mux.HandleFunc("GET /api/v1/health", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")

		if err := db.PingContext(r.Context()); err != nil {
			w.WriteHeader(http.StatusServiceUnavailable)
			json.NewEncoder(w).Encode(map[string]string{
				"status": "unhealthy",
			})
			return
		}

		json.NewEncoder(w).Encode(map[string]string{
			"status":   "ok",
			"service":  "GT Mod Manager",
			"version":  "0.1.0",
			"database": "connected",
		})
	})

	analytics.RegisterDownloadRoutes(mux, db)
	if err := web.RegisterRoutes(mux, db, authAPI.SessionUser); err != nil {
		log.Fatal("Website initialization failed: ", err)
	}

	server := &http.Server{
		Addr:              addr,
		Handler:           recorder.Middleware(mux),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		IdleTimeout:       120 * time.Second,
		MaxHeaderBytes:    32 * 1024,
	}

	log.Printf("GT Mod Manager listening on %s", addr)
	log.Fatal(server.ListenAndServe())
}
