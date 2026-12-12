package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"lure.local/server/internal/ai"
	"lure.local/server/internal/arena"
	"lure.local/server/internal/challengeasset"
	"lure.local/server/internal/config"
	"lure.local/server/internal/database"
	"lure.local/server/internal/httpapi"
	"lure.local/server/internal/instances"
	"lure.local/server/internal/model"
	"lure.local/server/internal/submission"
	"lure.local/server/internal/webui"
)

var version = "dev"

func main() {
	command := "serve"
	if len(os.Args) > 1 {
		command = os.Args[1]
	}
	var err error
	switch command {
	case "serve":
		err = run()
	case "migrate":
		err = migrateDatabase()
	case "backup":
		err = backupDatabase()
	case "seed-test-data":
		err = seedTestData()
	case "seed-demo":
		err = seedDemoData()
	case "seed-initial-data":
		err = seedInitialData()
	case "import-system-knowledge":
		err = importSystemKnowledge()
	case "healthcheck":
		err = runHealthcheck()
	case "version":
		fmt.Println(version)
		return
	default:
		err = fmt.Errorf("unknown command %q (use serve, migrate, backup, seed-test-data, seed-initial-data, import-system-knowledge, healthcheck, or version)", command)
	}
	if err != nil {
		slog.Error("server stopped", "error", err)
		os.Exit(1)
	}
}

func run() error {
	cfg, err := loadRuntimeConfig()
	if err != nil {
		return err
	}

	store, err := database.Open(cfg.Database)
	if err != nil {
		return err
	}
	defer store.Close()

	// Migrations are idempotent: a fresh database (single-file all-in-one
	// deploy) is initialized on first start, an older one is upgraded in place.
	if err := store.Migrate(); err != nil {
		return fmt.Errorf("migrate database: %w", err)
	}
	if err := store.EnsureAdministrator(os.Getenv("ADMIN_PASSWORD")); err != nil {
		return fmt.Errorf("initialize administrator: %w", err)
	}
	sessionCtx, stopSessionCleanup := context.WithCancel(context.Background())
	defer stopSessionCleanup()
	go func() {
		ticker := time.NewTicker(1 * time.Hour)
		defer ticker.Stop()
		for {
			select {
			case <-sessionCtx.Done():
				return
			case <-ticker.C:
				if err := store.ORM.WithContext(context.Background()).Where("expires_at <= ?", time.Now()).Delete(&model.Session{}).Error; err != nil {
					slog.Warn("session cleanup failed", "error", err)
				}
			}
		}
	}()

	provider, err := arena.NewProvider(cfg.Arena.Provider, time.Hour, arena.KubernetesOptions{
		KubeconfigData: cfg.Arena.KubeconfigData, Namespace: cfg.Arena.Namespace,
		DeploymentID: cfg.Arena.DeploymentID, StartupTimeout: cfg.Arena.StartupTimeout,
		ImageRegistry: cfg.Arena.ImageRegistry, ImagePullSecret: cfg.Arena.ImagePullSecret,
		ServiceAccount: cfg.Arena.ServiceAccount,
	})
	if err != nil {
		return fmt.Errorf("configure arena provider: %w", err)
	}
	instanceService := instances.NewService(store.ORM, provider)
	assetStore, err := challengeasset.New(challengeasset.Options{
		Endpoint: cfg.ChallengeAssets.Endpoint, AccessKey: cfg.ChallengeAssets.AccessKey,
		SecretKey: cfg.ChallengeAssets.SecretKey, Bucket: cfg.ChallengeAssets.Bucket,
		Secure: cfg.ChallengeAssets.Secure,
	})
	if err != nil {
		return fmt.Errorf("configure challenge attachment storage: %w", err)
	}
	if cfg.ChallengeAssets.LocalDir != "" {
		local, err := challengeasset.NewLocal(cfg.ChallengeAssets.LocalDir)
		if err != nil {
			return fmt.Errorf("open local catalog: %w", err)
		}
		defer local.Close()
		assetStore = local
	}
	instanceService.SetAttachmentStore(assetStore)
	submissionService := submission.NewService(store.ORM)
	submissionService.SetInstanceDestroyer(instanceService)

	aiConfiguration := ai.NewConfiguration(store.ORM)
	aiService := ai.NewService(store.ORM, aiConfiguration.Settings)
	submissionService.SetProfileWake(aiService.WakeProfileMaintenance)

	workerCtx, stopWorker := context.WithCancel(context.Background())
	defer stopWorker()
	go ai.NewWorker(aiService, ai.APIClientFactory).Run(workerCtx)
	go aiService.WarmKnowledgeVectors(workerCtx)
	go func() {
		_ = instances.NewReconciler(instanceService).Run(workerCtx)
	}()

	router := httpapi.NewRouter(httpapi.Dependencies{
		Database:        store.SQL,
		ORM:             store.ORM,
		Submissions:     submissionService,
		AI:              aiService,
		Instances:       instanceService,
		Version:         version,
		CORSOrigins:     cfg.CORSOrigins,
		Auth:            cfg.Auth,
		BackupDir:       cfg.BackupDir,
		AIConfiguration: aiConfiguration,
	})

	server := &http.Server{
		Addr: cfg.HTTPAddr,
		// Single binary serves both the embedded frontend and the API.
		Handler:           webui.Mount(router),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       15 * time.Second,
		// Model calls have an 80-second cap. Leave time for the API response to
		// be serialized and delivered after the provider returns.
		WriteTimeout: 100 * time.Second,
		IdleTimeout:  60 * time.Second,
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	serverErrors := make(chan error, 1)
	go func() {
		slog.Info("server listening", "addr", cfg.HTTPAddr, "environment", cfg.Environment,
			"database", cfg.Database.Driver)
		slog.Info("Lure is running", "site", webui.SiteURL(cfg.HTTPAddr), "api", webui.SiteURL(cfg.HTTPAddr)+"api/v1/health")
		serverErrors <- server.ListenAndServe()
	}()

	select {
	case <-ctx.Done():
		shutdownCtx, cancel := context.WithTimeout(context.Background(), cfg.ShutdownTimeout)
		defer cancel()
		if err := server.Shutdown(shutdownCtx); err != nil {
			return fmt.Errorf("shutdown server: %w", err)
		}
		return nil
	case err := <-serverErrors:
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return fmt.Errorf("serve HTTP: %w", err)
	}
}

// loadRuntimeConfig gives the server and all CLI commands the same view of
// configuration. In particular, relative SQLite paths must resolve beside
// the executable, otherwise a seed command can populate a different database
// from the one used by the running server.
func loadRuntimeConfig() (config.Config, error) {
	runtimeDir := ""
	if executable, err := os.Executable(); err == nil {
		runtimeDir = filepath.Dir(executable)
		if err := config.LoadDotEnvFile(filepath.Join(runtimeDir, ".env")); err != nil {
			return config.Config{}, err
		}
	}
	cfg, err := config.Load()
	if err != nil {
		return config.Config{}, fmt.Errorf("load config: %w", err)
	}
	return cfg.WithRuntimePaths(runtimeDir), nil
}

func openRuntimeStore() (*database.Store, config.Config, error) {
	cfg, err := loadRuntimeConfig()
	if err != nil {
		return nil, config.Config{}, err
	}
	store, err := database.Open(cfg.Database)
	if err != nil {
		return nil, config.Config{}, err
	}
	return store, cfg, nil
}

func demoAccountPassword(cfg config.Config) (string, error) {
	password := os.Getenv("DEMO_ACCOUNT_PASSWORD")
	if password == "" {
		if cfg.Environment == "production" {
			return "", errors.New("DEMO_ACCOUNT_PASSWORD is required in production")
		}
		return "", errors.New("set DEMO_ACCOUNT_PASSWORD before seeding demo accounts")
	}
	return password, nil
}

func seedTestData() error {
	store, cfg, err := openRuntimeStore()
	if err != nil {
		return err
	}
	defer store.Close()
	password, err := demoAccountPassword(cfg)
	if err != nil {
		return err
	}
	if err := store.Migrate(); err != nil {
		return err
	}
	if err := store.SeedTestData(password); err != nil {
		return err
	}
	slog.Info("fixed test accounts ready", "teachers", 3, "classes_per_teacher", 2, "students", 55)
	return nil
}

// seedDemoData is the one-step local setup command. Keep seed-test-data for
// CI and callers that intentionally only need identities and classes.
func seedDemoData() error {
	store, cfg, err := openRuntimeStore()
	if err != nil {
		return err
	}
	defer store.Close()
	password, err := demoAccountPassword(cfg)
	if err != nil {
		return err
	}
	if err := store.Migrate(); err != nil {
		return err
	}
	if err := store.SeedTestData(password); err != nil {
		return err
	}
	if err := store.SeedInitialRecords(); err != nil {
		return err
	}
	slog.Info("demo data ready", "teachers", 3, "classes", 6, "students", 55,
		"students_with_progress", 54, "student01_progress", 0)
	return nil
}

func seedInitialData() error {
	store, _, err := openRuntimeStore()
	if err != nil {
		return err
	}
	defer store.Close()
	if err := store.Migrate(); err != nil {
		return err
	}
	if err := store.SeedInitialRecords(); err != nil {
		return err
	}
	slog.Info("initial database records ready", "ai_source", "database", "students_with_progress", 54, "student01_progress", 0)
	return nil
}

func migrateDatabase() error {
	store, _, err := openRuntimeStore()
	if err != nil {
		return err
	}
	defer store.Close()
	if err := store.Migrate(); err != nil {
		return err
	}
	version, err := store.SchemaVersion()
	if err != nil {
		return err
	}
	slog.Info("database migrations complete", "version", version)
	return nil
}

func importSystemKnowledge() error {
	if len(os.Args) != 3 {
		return errors.New("usage: lure import-system-knowledge <cleaned-txt-directory>")
	}
	store, _, err := openRuntimeStore()
	if err != nil {
		return err
	}
	defer store.Close()
	if err := store.Migrate(); err != nil {
		return err
	}
	count, err := ai.ImportSystemKnowledge(context.Background(), store.ORM, os.Args[2])
	if err != nil {
		return err
	}
	slog.Info("system knowledge imported", "sources", count)
	return nil
}

func backupDatabase() error {
	store, cfg, err := openRuntimeStore()
	if err != nil {
		return err
	}
	defer store.Close()
	if err := store.RequireCurrentSchema(); err != nil {
		return err
	}
	record, err := database.NewBackupService(store.SQL, store.ORM, cfg.BackupDir).Create(context.Background())
	if err != nil {
		return err
	}
	slog.Info("database backup complete", "file", record.FileName, "bytes", record.SizeBytes)
	return nil
}

func runHealthcheck() error {
	client := &http.Client{Timeout: 3 * time.Second}
	response, err := client.Get(config.HealthcheckURL())
	if err != nil {
		return fmt.Errorf("healthcheck request: %w", err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return fmt.Errorf("healthcheck returned %s", response.Status)
	}
	return nil
}
