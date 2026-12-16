package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/WishingSkin/WishingSkin/internal/backup"
	"github.com/WishingSkin/WishingSkin/internal/bsmigration"
	"github.com/WishingSkin/WishingSkin/internal/config"
	"github.com/WishingSkin/WishingSkin/internal/httpapi"
	"github.com/WishingSkin/WishingSkin/internal/store"
	"github.com/WishingSkin/WishingSkin/internal/textureimport"
	"github.com/WishingSkin/WishingSkin/internal/turnstile"
	"github.com/WishingSkin/WishingSkin/web"
)

// Overridable at release build time via -ldflags "-X main.buildVersion=1.0.0".
var buildVersion = "0.1.0-dev"

func main() {
	if err := run(); err != nil {
		slog.Error("command failed", "reason", err.Error())
		os.Exit(1)
	}
}
func run() error {
	command := "serve"
	if len(os.Args) > 1 {
		command = os.Args[1]
	}
	if command == "preflight" {
		flags := flag.NewFlagSet(command, flag.ContinueOnError)
		path := flags.String("snapshot", "", "offline snapshot JSON")
		source := flags.String("source-textures", "", "source texture directory")
		if err := flags.Parse(os.Args[2:]); err != nil {
			return err
		}
		snap, err := bsmigration.Load(*path)
		if err != nil {
			return err
		}
		report, err := bsmigration.Preflight(snap, *source)
		_ = json.NewEncoder(os.Stdout).Encode(report)
		return err
	}
	if command == "export-bs" {
		return exportBS()
	}
	if command == "decrypt-backup" {
		return decryptBackupArchive()
	}
	if command != "serve" && command != "migrate" && command != "import-bs" && command != "create-admin" && command != "backup" && command != "restore" && command != "import-textures" {
		return fmt.Errorf("unknown command: %s (serve, migrate, export-bs, preflight, import-bs, import-textures, create-admin, backup, restore, decrypt-backup)", command)
	}
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	openCtx, stop := context.WithTimeout(ctx, 15*time.Second)
	db, err := store.Open(openCtx, cfg.Driver, cfg.DSN)
	stop()
	if err != nil {
		return fmt.Errorf("database connection failed (check driver and DSN)")
	}
	defer db.Close()
	if command == "backup" || command == "restore" {
		flags := flag.NewFlagSet(command, flag.ContinueOnError)
		path := flags.String("directory", "", "backup directory (new for backup, existing for restore)")
		offline := flags.Bool("offline", false, "confirm all application and CLI writes have stopped")
		if err := flags.Parse(os.Args[2:]); err != nil {
			return err
		}
		if *path == "" || !*offline || flags.NArg() != 0 {
			return fmt.Errorf("directory and offline confirmation required; stop all writes first")
		}
		var report backup.Report
		if command == "backup" {
			report, err = backup.Export(ctx, db, cfg.TextureDir, *path, cfg.PluginDir)
		} else {
			report, err = backup.Restore(ctx, db, *path, cfg.TextureDir, cfg.PluginDir)
		}
		if err == nil {
			err = json.NewEncoder(os.Stdout).Encode(report)
		}
		return err
	}
	if command == "import-textures" {
		return importTextures(ctx, db, cfg, os.Args[2:], os.Stdout)
	}
	migrateCtx, stop := context.WithTimeout(ctx, 60*time.Second)
	err = db.Migrate(migrateCtx)
	stop()
	if err != nil {
		return fmt.Errorf("schema migration failed: %w", err)
	}
	if command == "migrate" {
		slog.Info("schema ready")
		return nil
	}
	if command == "create-admin" {
		return createAdmin(ctx, db)
	}
	if command == "import-bs" {
		flags := flag.NewFlagSet(command, flag.ContinueOnError)
		path := flags.String("snapshot", "", "offline snapshot JSON")
		source := flags.String("source-textures", "", "source texture directory")
		if err := flags.Parse(os.Args[2:]); err != nil {
			return err
		}
		snap, err := bsmigration.Load(*path)
		if err != nil {
			return err
		}
		keyPath := os.Getenv("WS_SETTINGS_KEY_FILE")
		if keyPath == "" {
			keyPath = filepath.Join(cfg.TextureDir, ".settings.key")
		}
		settingsKey, err := config.SettingsKey(keyPath)
		if err != nil {
			return fmt.Errorf("settings key unavailable: %w", err)
		}
		report, err := bsmigration.ImportWithSettingsKey(ctx, db, snap, *source, cfg.TextureDir, settingsKey)
		_ = json.NewEncoder(os.Stdout).Encode(report)
		return err
	}
	assets, err := fs.Sub(web.Assets, "dist")
	if err != nil {
		return err
	}
	apiConfig := httpapi.Config{PluginDir: cfg.PluginDir, OfficialPluginPublicKeys: cfg.OfficialPluginPublicKeys, CommunityPlugins: communityPlugins(), PublicURL: cfg.PublicURL, TextureDir: cfg.TextureDir, Version: buildVersion, Assets: assets, TurnstileSiteKey: cfg.TurnstileSiteKey, TrustedProxies: cfg.TrustedProxies, MigrationCacheTTL: 3 * time.Second}
	apiConfig.TextureAccountLimitBytes = cfg.TextureAccountLimitBytes
	apiConfig.TextureSiteLimitBytes = cfg.TextureSiteLimitBytes
	keyPath := os.Getenv("WS_SETTINGS_KEY_FILE")
	if keyPath == "" {
		keyPath = filepath.Join(cfg.TextureDir, ".settings.key")
	}
	// A restored encrypted configuration must never silently generate a replacement key.
	var encryptedCount int
	if err := db.DB.QueryRowContext(ctx, "SELECT (SELECT COUNT(*) FROM settings WHERE setting_key IN ('service_config','oidc_config','oidc_providers','object_storage_config','backup_offsite_config','external_connectors','oauth_signing_key','minecraft_verify_config')) + (SELECT COUNT(*) FROM webhook_subscriptions) + (SELECT COUNT(*) FROM plugins WHERE settings_json<>'{}')").Scan(&encryptedCount); err != nil {
		return fmt.Errorf("cannot inspect service settings")
	}
	if encryptedCount > 0 {
		if _, err := os.Stat(keyPath); err != nil {
			return fmt.Errorf("service settings key missing; restore the original key file")
		}
	}
	apiConfig.SettingsKey, err = config.SettingsKey(keyPath)
	if err != nil {
		return fmt.Errorf("settings key unavailable: %w", err)
	}
	apiConfig.SMTP = cfg.SMTP
	apiConfig.TurnstileSecret = cfg.TurnstileSecret
	if cfg.SMTP != nil {
		apiConfig.MailSender = cfg.SMTP
	}
	if cfg.TurnstileSecret != "" {
		origin, err := url.Parse(cfg.PublicURL)
		if err != nil {
			return fmt.Errorf("invalid public origin")
		}
		apiConfig.Challenge = &turnstile.Client{Secret: cfg.TurnstileSecret, Hostname: origin.Hostname()}
	}
	app, err := httpapi.New(db, apiConfig)
	if err != nil {
		return err
	}
	workerCtx, stopWorker := context.WithCancel(ctx)
	workerDone := make(chan struct{})
	go func() { defer close(workerDone); app.RunBackground(workerCtx) }()
	defer func() { stopWorker(); <-workerDone; app.WaitBackground() }()
	server := &http.Server{Addr: cfg.Listen, Handler: app, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 15 * time.Second, WriteTimeout: 30 * time.Second, IdleTimeout: 60 * time.Second}
	stopped := make(chan error, 1)
	go func() { stopped <- server.ListenAndServe() }()
	slog.Info("WishingSkin listening", "address", cfg.Listen)
	select {
	case err := <-stopped:
		if err == http.ErrServerClosed {
			return nil
		}
		return err
	case <-ctx.Done():
		shutdownCtx, done := context.WithTimeout(context.Background(), 10*time.Second)
		defer done()
		return server.Shutdown(shutdownCtx)
	}
}

func importTextures(ctx context.Context, db *store.Store, cfg config.Config, args []string, output io.Writer) error {
	options := textureimport.Options{TextureDir: cfg.TextureDir, AccountLimitBytes: cfg.TextureAccountLimitBytes, SiteLimitBytes: cfg.TextureSiteLimitBytes}
	flags := flag.NewFlagSet("import-textures", flag.ContinueOnError)
	flags.StringVar(&options.Dir, "dir", "", "source directory of PNG files")
	flags.BoolVar(&options.Recursive, "recursive", false, "include subdirectories")
	flags.StringVar(&options.Owner, "owner", "", "target user ID or email")
	flags.StringVar(&options.Kind, "kind", "auto", "auto, skin or cape")
	flags.StringVar(&options.Model, "model", "default", "default or slim")
	flags.BoolVar(&options.Public, "public", false, "mark imported records public")
	flags.StringVar(&options.Category, "category", "", "configured category")
	tags := flags.String("tags", "", "comma-separated tags")
	flags.BoolVar(&options.DryRun, "dry-run", false, "preview without importing files or records")
	flags.BoolVar(&options.SkipReview, "skip-review", false, "bypass upload review")
	flags.BoolVar(&options.SkipDuplicates, "skip-duplicates", true, "skip existing records for the owner, file and kind")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if flags.NArg() != 0 {
		return fmt.Errorf("unexpected positional arguments")
	}
	options.Tags = strings.Split(*tags, ",")
	if options.Dir == "" || strings.TrimSpace(options.Owner) == "" {
		return fmt.Errorf("--dir and --owner are required")
	}
	if options.DryRun {
		var schema int
		if err := db.DB.QueryRowContext(ctx, "SELECT COALESCE(MAX(version),0) FROM schema_migrations").Scan(&schema); err != nil || schema != store.CurrentSchemaVersion {
			return fmt.Errorf("dry-run requires schema %d; run migrate first", store.CurrentSchemaVersion)
		}
	} else {
		migrateCtx, cancel := context.WithTimeout(ctx, 60*time.Second)
		err := db.Migrate(migrateCtx)
		cancel()
		if err != nil {
			return fmt.Errorf("schema migration failed: %w", err)
		}
		keyPath := os.Getenv("WS_SETTINGS_KEY_FILE")
		if keyPath == "" {
			keyPath = filepath.Join(cfg.TextureDir, ".settings.key")
		}
		key, err := os.ReadFile(keyPath)
		if err == nil && len(key) == 32 {
			options.SettingsKey = key
		}
	}
	report, err := textureimport.Run(ctx, db, options)
	if encodeErr := json.NewEncoder(output).Encode(report); encodeErr != nil {
		return encodeErr
	}
	return err
}

func exportBS() error {
	flags := flag.NewFlagSet("export-bs", flag.ContinueOnError)
	info := flags.String("source-info", "", "confirmed source metadata JSON (Source object)")
	output := flags.String("output", "", "new snapshot JSON file")
	prefix := flags.String("table-prefix", "", "source table prefix")
	if err := flags.Parse(os.Args[2:]); err != nil {
		return err
	}
	if *output == "" || *info == "" || os.Getenv("WS_BS_SOURCE_DSN") == "" {
		return fmt.Errorf("source-info, output and WS_BS_SOURCE_DSN are required")
	}
	f, err := os.Open(*info)
	if err != nil {
		return err
	}
	defer f.Close()
	var source bsmigration.Source
	decoder := json.NewDecoder(f)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&source); err != nil {
		return fmt.Errorf("invalid source metadata JSON")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	db, err := store.Open(ctx, "mysql", os.Getenv("WS_BS_SOURCE_DSN"))
	if err != nil {
		return fmt.Errorf("cannot connect to source database (check source DSN)")
	}
	defer db.Close()
	snap, err := bsmigration.ExportMySQL(ctx, db.DB, bsmigration.ExportOptions{Source: source, TablePrefix: *prefix})
	if err != nil {
		return err
	}
	out, err := os.OpenFile(*output, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	err = json.NewEncoder(out).Encode(snap)
	if err == nil {
		err = out.Sync()
	}
	closeErr := out.Close()
	if err != nil {
		return err
	}
	return closeErr
}

func decryptBackupArchive() error {
	flags := flag.NewFlagSet("decrypt-backup", flag.ContinueOnError)
	input := flags.String("input", "", "encrypted or plain backup archive path")
	output := flags.String("output", "", "destination directory for unpacked backup")
	passEnv := flags.String("passphrase-env", "WS_BACKUP_PASSPHRASE", "environment variable containing archive passphrase")
	passFile := flags.String("passphrase-file", "", "file containing archive passphrase")
	if err := flags.Parse(os.Args[2:]); err != nil {
		return err
	}
	if strings.TrimSpace(*input) == "" || strings.TrimSpace(*output) == "" || flags.NArg() != 0 {
		return fmt.Errorf("--input and --output are required")
	}
	passphrase := ""
	if strings.TrimSpace(*passFile) != "" {
		raw, err := os.ReadFile(*passFile)
		if err != nil {
			return fmt.Errorf("read passphrase file: %w", err)
		}
		passphrase = strings.TrimRight(string(raw), "\r\n")
	} else if strings.TrimSpace(*passEnv) != "" {
		passphrase = os.Getenv(*passEnv)
	}
	if err := backup.UnpackArchive(*input, *output, passphrase); err != nil {
		return err
	}
	return json.NewEncoder(os.Stdout).Encode(map[string]string{"output": *output, "status": "unpacked"})
}
