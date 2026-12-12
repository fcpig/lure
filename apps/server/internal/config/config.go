package config

import (
	"encoding/base64"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

type Config struct {
	Environment     string
	HTTPAddr        string
	ShutdownTimeout time.Duration
	Database        DatabaseConfig
	CORSOrigins     []string
	Auth            AuthConfig
	BackupDir       string
	Arena           ArenaConfig
	ChallengeAssets ChallengeAssetConfig
}

// LocalDir is only used for a development/test memory arena without OSS.
type ChallengeAssetConfig struct {
	LocalDir  string
	Endpoint  string
	AccessKey string
	SecretKey string
	Bucket    string
	Secure    bool
}

type ArenaConfig struct {
	Provider        string
	KubeconfigData  []byte
	Namespace       string
	DeploymentID    string
	ImageRegistry   string
	ImagePullSecret string
	ServiceAccount  string
	StartupTimeout  time.Duration
}

type AuthConfig struct {
	SessionCookieName string
	SessionTTL        time.Duration
	CookieSecure      bool
	TrustedProxyCIDRs []string
}

type DatabaseConfig struct {
	Driver string
	DSN    string
}

type stableConfig struct {
	fixed           bool
	environment     string
	shutdownTimeout time.Duration
	databaseDriver  string
	sessionCookie   string
	sessionTTL      time.Duration
}

func Load() (Config, error) {
	stable := stableConfigValues()
	shutdownTimeout := stable.shutdownTimeout
	if !stable.fixed {
		var err error
		shutdownTimeout, err = durationFromEnv("SHUTDOWN_TIMEOUT", shutdownTimeout)
		if err != nil {
			return Config{}, err
		}
	}

	sessionTTL := stable.sessionTTL
	if !stable.fixed {
		var err error
		sessionTTL, err = durationFromEnv("AUTH_SESSION_TTL", sessionTTL)
		if err != nil {
			return Config{}, err
		}
	}
	environment := stable.environment
	cookieSecure := environment == "production"
	if !stable.fixed && environment != "production" {
		environment = stringFromEnv("APP_ENV", environment)
		var err error
		cookieSecure, err = boolFromEnv("AUTH_COOKIE_SECURE", cookieSecure)
		if err != nil {
			return Config{}, err
		}
	}
	if environment == "production" {
		cookieSecure = true
	}
	databaseDriver := stable.databaseDriver
	sessionCookie := stable.sessionCookie
	if !stable.fixed {
		databaseDriver = strings.ToLower(stringFromEnv("DATABASE_DRIVER", databaseDriver))
		sessionCookie = stringFromEnv("AUTH_SESSION_COOKIE", sessionCookie)
	}
	kubeconfigData, err := kubeconfigFromEnv()
	if err != nil {
		return Config{}, err
	}
	cfg := Config{
		Environment:     environment,
		HTTPAddr:        stringFromEnv("HTTP_ADDR", ":8080"),
		ShutdownTimeout: shutdownTimeout,
		Database: DatabaseConfig{
			Driver: databaseDriver,
			DSN: stringFromEnv("DATABASE_DSN",
				"file:lure.db?_pragma=foreign_keys(1)&_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)&_txlock=immediate"),
		},
		CORSOrigins: csvFromEnv("CORS_ALLOWED_ORIGINS", []string{"http://localhost:3000"}),
		Auth: AuthConfig{
			SessionCookieName: sessionCookie,
			SessionTTL:        sessionTTL,
			CookieSecure:      cookieSecure,
			TrustedProxyCIDRs: csvFromEnv("TRUSTED_PROXY_CIDRS", nil),
		},
		BackupDir: stringFromEnv("DATABASE_BACKUP_DIR", "data/backups"),
		Arena: ArenaConfig{
			Provider:        stringFromEnv("ARENA_PROVIDER", "memory"),
			KubeconfigData:  kubeconfigData,
			Namespace:       stringFromEnv("ARENA_NAMESPACE", ""),
			DeploymentID:    stringFromEnv("ARENA_DEPLOYMENT_ID", ""),
			ImageRegistry:   stringFromEnv("ARENA_IMAGE_REGISTRY", ""),
			ImagePullSecret: stringFromEnv("ARENA_IMAGE_PULL_SECRET", ""),
			ServiceAccount:  stringFromEnv("ARENA_SERVICE_ACCOUNT", ""),
			StartupTimeout:  50 * time.Second,
		},
		ChallengeAssets: ChallengeAssetConfig{
			LocalDir:  stringFromEnv("CHALLENGE_ASSETS_LOCAL_DIR", ""),
			Endpoint:  stringFromEnv("CHALLENGE_ASSETS_OSS_ENDPOINT", ""),
			AccessKey: stringFromEnv("CHALLENGE_ASSETS_OSS_ACCESS_KEY", ""),
			SecretKey: stringFromEnv("CHALLENGE_ASSETS_OSS_SECRET_KEY", ""),
			Bucket:    stringFromEnv("CHALLENGE_ASSETS_OSS_BUCKET", ""),
			Secure:    true,
		},
	}
	if !stable.fixed {
		secure, err := boolFromEnv("CHALLENGE_ASSETS_OSS_SECURE", cfg.ChallengeAssets.Secure)
		if err != nil {
			return Config{}, err
		}
		cfg.ChallengeAssets.Secure = secure
	}
	if !stable.fixed {
		startupTimeout, err := durationFromEnv("ARENA_STARTUP_TIMEOUT", cfg.Arena.StartupTimeout)
		if err != nil {
			return Config{}, err
		}
		cfg.Arena.StartupTimeout = startupTimeout
	}

	if err := cfg.Validate(); err != nil {
		return Config{}, err
	}

	return cfg, nil
}

// WithRuntimePaths resolves relative SQLite and backup paths against the
// executable directory. A release can therefore be launched by absolute path
// from any working directory while keeping its data beside the executable.
func (c Config) WithRuntimePaths(baseDir string) Config {
	baseDir = strings.TrimSpace(baseDir)
	if baseDir == "" {
		return c
	}
	c.Database.DSN = resolveSQLiteDSN(c.Database.DSN, baseDir)
	if !filepath.IsAbs(c.BackupDir) {
		c.BackupDir = filepath.Join(baseDir, c.BackupDir)
	}
	return c
}

func resolveSQLiteDSN(dsn, baseDir string) string {
	const prefix = "file:"
	if !strings.HasPrefix(strings.ToLower(dsn), prefix) {
		return dsn
	}
	pathAndQuery := dsn[len(prefix):]
	path, query, hasQuery := strings.Cut(pathAndQuery, "?")
	if path == "" || path == ":memory:" || filepath.IsAbs(path) {
		return dsn
	}
	resolved := filepath.ToSlash(filepath.Join(baseDir, path))
	if hasQuery {
		return prefix + resolved + "?" + query
	}
	return prefix + resolved
}

// kubeconfigFromEnv keeps Kubernetes credentials in the ignored .env file.
// Base64 makes the multi-line YAML safe for conventional dotenv parsers while
// the provider still parses it in memory without creating a credential file.
func kubeconfigFromEnv() ([]byte, error) {
	raw := strings.TrimSpace(os.Getenv("ARENA_KUBECONFIG_B64"))
	if raw == "" {
		return nil, nil
	}
	decoded, err := base64.StdEncoding.DecodeString(raw)
	if err != nil {
		return nil, fmt.Errorf("decode ARENA_KUBECONFIG_B64: %w", err)
	}
	if len(decoded) == 0 {
		return nil, errors.New("ARENA_KUBECONFIG_B64 must not decode to an empty kubeconfig")
	}
	return decoded, nil
}

func (c Config) Validate() error {
	if strings.TrimSpace(c.HTTPAddr) == "" {
		return errors.New("HTTP_ADDR must not be empty")
	}
	if c.Database.Driver != "sqlite" {
		return fmt.Errorf("unsupported DATABASE_DRIVER %q", c.Database.Driver)
	}
	if strings.TrimSpace(c.Database.DSN) == "" {
		return errors.New("DATABASE_DSN must not be empty")
	}
	if strings.TrimSpace(c.Auth.SessionCookieName) == "" {
		return errors.New("AUTH_SESSION_COOKIE must not be empty")
	}
	if c.Auth.SessionTTL <= 0 {
		return errors.New("AUTH_SESSION_TTL must be positive")
	}
	for _, cidr := range c.Auth.TrustedProxyCIDRs {
		if _, _, err := net.ParseCIDR(cidr); err != nil {
			return fmt.Errorf("parse TRUSTED_PROXY_CIDRS entry %q: %w", cidr, err)
		}
	}
	if strings.TrimSpace(c.BackupDir) == "" {
		return errors.New("DATABASE_BACKUP_DIR must not be empty")
	}
	assetFields := map[string]string{
		"CHALLENGE_ASSETS_OSS_ENDPOINT":   c.ChallengeAssets.Endpoint,
		"CHALLENGE_ASSETS_OSS_ACCESS_KEY": c.ChallengeAssets.AccessKey,
		"CHALLENGE_ASSETS_OSS_SECRET_KEY": c.ChallengeAssets.SecretKey,
		"CHALLENGE_ASSETS_OSS_BUCKET":     c.ChallengeAssets.Bucket,
	}
	configuredAssetFields := 0
	missingAssetFields := make([]string, 0, len(assetFields))
	for name, value := range assetFields {
		if strings.TrimSpace(value) == "" {
			missingAssetFields = append(missingAssetFields, name)
		} else {
			configuredAssetFields++
		}
	}
	if configuredAssetFields > 0 && len(missingAssetFields) > 0 {
		return fmt.Errorf("challenge attachment storage is partially configured; missing %s", strings.Join(missingAssetFields, ", "))
	}
	if c.ChallengeAssets.LocalDir != "" && (configuredAssetFields != 0 || c.Arena.Provider != "memory" || (c.Environment != "development" && c.Environment != "test")) {
		return errors.New("CHALLENGE_ASSETS_LOCAL_DIR requires development or test with memory and no OSS settings")
	}
	if c.Environment == "production" && configuredAssetFields == 0 {
		return errors.New("challenge attachment storage is required in production; configure CHALLENGE_ASSETS_OSS_ENDPOINT, CHALLENGE_ASSETS_OSS_ACCESS_KEY, CHALLENGE_ASSETS_OSS_SECRET_KEY, and CHALLENGE_ASSETS_OSS_BUCKET")
	}
	switch c.Arena.Provider {
	case "memory":
	case "kubernetes":
		if strings.TrimSpace(c.Arena.DeploymentID) == "" {
			return errors.New("ARENA_DEPLOYMENT_ID must not be empty when ARENA_PROVIDER=kubernetes")
		}
		if c.Arena.StartupTimeout <= 0 {
			return errors.New("ARENA_STARTUP_TIMEOUT must be positive")
		}
	default:
		return fmt.Errorf("unsupported ARENA_PROVIDER %q", c.Arena.Provider)
	}
	return nil
}

func boolFromEnv(key string, fallback bool) (bool, error) {
	value := strings.TrimSpace(os.Getenv(key))
	if value == "" {
		return fallback, nil
	}
	parsed, err := strconv.ParseBool(value)
	if err != nil {
		return false, fmt.Errorf("parse %s: %w", key, err)
	}
	return parsed, nil
}

func stringFromEnv(key, fallback string) string {
	if value := strings.TrimSpace(os.Getenv(key)); value != "" {
		return value
	}
	return fallback
}

func durationFromEnv(key string, fallback time.Duration) (time.Duration, error) {
	value := strings.TrimSpace(os.Getenv(key))
	if value == "" {
		return fallback, nil
	}
	parsed, err := time.ParseDuration(value)
	if err != nil {
		return 0, fmt.Errorf("parse %s: %w", key, err)
	}
	return parsed, nil
}

func intFromEnv(key string, fallback int) (int, error) {
	value := strings.TrimSpace(os.Getenv(key))
	if value == "" {
		return fallback, nil
	}
	parsed, err := strconv.Atoi(value)
	if err != nil {
		return 0, fmt.Errorf("parse %s: %w", key, err)
	}
	return parsed, nil
}

func csvFromEnv(key string, fallback []string) []string {
	value := strings.TrimSpace(os.Getenv(key))
	if value == "" {
		return fallback
	}
	parts := strings.Split(value, ",")
	result := make([]string, 0, len(parts))
	for _, part := range parts {
		if item := strings.TrimSpace(part); item != "" {
			result = append(result, item)
		}
	}
	return result
}

func HealthcheckURL() string {
	if value := strings.TrimSpace(os.Getenv("HEALTHCHECK_URL")); value != "" {
		return value
	}
	port := "8080"
	address := strings.TrimSpace(os.Getenv("HTTP_ADDR"))
	if address == "" {
		address = ":8080"
	}
	if _, parsedPort, err := net.SplitHostPort(address); err == nil && parsedPort != "" {
		port = parsedPort
	} else if parsedPort := strings.TrimPrefix(address, ":"); parsedPort != "" {
		if _, err := strconv.Atoi(parsedPort); err == nil {
			port = parsedPort
		}
	}
	return fmt.Sprintf("http://127.0.0.1:%s/api/v1/health/ready", port)
}
