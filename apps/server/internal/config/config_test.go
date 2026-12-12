package config

import (
	"encoding/base64"
	"os"
	"path/filepath"
	"testing"
)

func TestLoadDefaults(t *testing.T) {
	cfg, err := Load()
	if err != nil {
		t.Fatalf("load config: %v", err)
	}
	if cfg.Database.Driver != "sqlite" {
		t.Fatalf("database driver = %q", cfg.Database.Driver)
	}
	if cfg.Auth.SessionCookieName != "lure_session" || cfg.Auth.CookieSecure {
		t.Fatalf("unexpected auth defaults: %#v", cfg.Auth)
	}
}

func TestLoadDecodesKubeconfigFromEnvironment(t *testing.T) {
	encoded := base64.StdEncoding.EncodeToString([]byte("apiVersion: v1\nkind: Config\n"))
	t.Setenv("ARENA_KUBECONFIG_B64", encoded)
	cfg, err := Load()
	if err != nil {
		t.Fatalf("load config: %v", err)
	}
	if got := string(cfg.Arena.KubeconfigData); got != "apiVersion: v1\nkind: Config\n" {
		t.Fatalf("decoded kubeconfig = %q", got)
	}
}

func TestLoadRejectsInvalidKubeconfigEncoding(t *testing.T) {
	t.Setenv("ARENA_KUBECONFIG_B64", "not base64")
	if _, err := Load(); err == nil {
		t.Fatal("Load succeeded with invalid kubeconfig encoding")
	}
}

func TestLoadRequiresDeploymentIDForKubernetes(t *testing.T) {
	t.Setenv("ARENA_PROVIDER", "kubernetes")
	t.Setenv("ARENA_DEPLOYMENT_ID", "")
	if _, err := Load(); err == nil {
		t.Fatal("Load succeeded without ARENA_DEPLOYMENT_ID")
	}
}

func TestLoadReadsKubernetesDeploymentID(t *testing.T) {
	t.Setenv("ARENA_PROVIDER", "kubernetes")
	t.Setenv("ARENA_DEPLOYMENT_ID", "lure-test")
	t.Setenv("ARENA_IMAGE_REGISTRY", "registry.example.com/team")
	t.Setenv("ARENA_IMAGE_PULL_SECRET", "lure-registry")
	t.Setenv("ARENA_SERVICE_ACCOUNT", "lure-challenge")
	cfg, err := Load()
	if err != nil {
		t.Fatalf("load config: %v", err)
	}
	if cfg.Arena.DeploymentID != "lure-test" {
		t.Fatalf("deployment ID = %q", cfg.Arena.DeploymentID)
	}
	if cfg.Arena.ImageRegistry != "registry.example.com/team" || cfg.Arena.ImagePullSecret != "lure-registry" || cfg.Arena.ServiceAccount != "lure-challenge" {
		t.Fatalf("image pull configuration = %#v", cfg.Arena)
	}
}

func TestLoadDotEnvFileLoadsMissingEnvironmentVariables(t *testing.T) {
	const loadedKey = "LURE_CONFIG_DOTENV_TEST_VALUE"
	previous, existed := os.LookupEnv(loadedKey)
	_ = os.Unsetenv(loadedKey)
	t.Cleanup(func() {
		if existed {
			_ = os.Setenv(loadedKey, previous)
		} else {
			_ = os.Unsetenv(loadedKey)
		}
	})
	file := filepath.Join(t.TempDir(), ".env")
	if err := os.WriteFile(file, []byte("# comment\n"+loadedKey+"='loaded value'\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := LoadDotEnvFile(file); err != nil {
		t.Fatalf("load .env: %v", err)
	}
	if got := os.Getenv(loadedKey); got != "loaded value" {
		t.Fatalf("loaded value = %q", got)
	}
}

func TestWithRuntimePathsKeepsDataBesideExecutable(t *testing.T) {
	baseDir := t.TempDir()
	cfg := Config{Database: DatabaseConfig{DSN: "file:lure.db?_pragma=foreign_keys(1)"}, BackupDir: "data/backups"}.WithRuntimePaths(baseDir)
	wantDatabase := "file:" + filepath.ToSlash(filepath.Join(baseDir, "lure.db")) + "?_pragma=foreign_keys(1)"
	if cfg.Database.DSN != wantDatabase {
		t.Fatalf("database DSN = %q, want %q", cfg.Database.DSN, wantDatabase)
	}
	if cfg.BackupDir != filepath.Join(baseDir, "data", "backups") {
		t.Fatalf("backup dir = %q", cfg.BackupDir)
	}
}

func TestRejectsUnknownDatabaseDriver(t *testing.T) {
	t.Setenv("DATABASE_DRIVER", "postgres")
	if _, err := Load(); err == nil {
		t.Fatal("Load succeeded, want unsupported driver error")
	}
}

func TestRejectsInvalidCookieSecureFlag(t *testing.T) {
	t.Setenv("AUTH_COOKIE_SECURE", "sometimes")
	if _, err := Load(); err == nil {
		t.Fatal("Load succeeded, want invalid boolean error")
	}
}

func TestRejectsInvalidTrustedProxyCIDR(t *testing.T) {
	t.Setenv("TRUSTED_PROXY_CIDRS", "not-a-network")
	if _, err := Load(); err == nil {
		t.Fatal("Load succeeded, want invalid trusted proxy CIDR error")
	}
}

func TestValidateRequiresCompleteChallengeAssetStorageInProduction(t *testing.T) {
	t.Setenv("APP_ENV", "development")
	t.Setenv("CHALLENGE_ASSETS_OSS_ENDPOINT", "")
	t.Setenv("CHALLENGE_ASSETS_OSS_ACCESS_KEY", "")
	t.Setenv("CHALLENGE_ASSETS_OSS_SECRET_KEY", "")
	t.Setenv("CHALLENGE_ASSETS_OSS_BUCKET", "")
	cfg, err := Load()
	if err != nil {
		t.Fatalf("load defaults: %v", err)
	}
	cfg.Environment = "production"
	cfg.ChallengeAssets = ChallengeAssetConfig{}
	if err := cfg.Validate(); err == nil {
		t.Fatal("Validate succeeded without production attachment storage")
	}

	cfg.ChallengeAssets = ChallengeAssetConfig{
		Endpoint: "objectstorage.example.com", AccessKey: "access", SecretKey: "secret", Bucket: "attachments", Secure: true,
	}
	if err := cfg.Validate(); err != nil {
		t.Fatalf("Validate rejected complete production attachment storage: %v", err)
	}
}

func TestValidateRejectsPartialChallengeAssetStorage(t *testing.T) {
	t.Setenv("APP_ENV", "development")
	t.Setenv("CHALLENGE_ASSETS_OSS_ENDPOINT", "")
	t.Setenv("CHALLENGE_ASSETS_OSS_ACCESS_KEY", "")
	t.Setenv("CHALLENGE_ASSETS_OSS_SECRET_KEY", "")
	t.Setenv("CHALLENGE_ASSETS_OSS_BUCKET", "")
	cfg, err := Load()
	if err != nil {
		t.Fatalf("load defaults: %v", err)
	}
	cfg.ChallengeAssets = ChallengeAssetConfig{Endpoint: "objectstorage.example.com"}
	if err := cfg.Validate(); err == nil {
		t.Fatal("Validate succeeded with partial attachment storage")
	}
}
