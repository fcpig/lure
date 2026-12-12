//go:build !release

package config

import "time"

// stableConfigValues contains the defaults used by local, non-release builds.
// Release builds replace these values with the production values in
// config_build_release.go, so they do not need to be deployed in .env.
func stableConfigValues() stableConfig {
	return stableConfig{
		fixed:           false,
		environment:     "development",
		shutdownTimeout: 10 * time.Second,
		databaseDriver:  "sqlite",
		sessionCookie:   "lure_session",
		sessionTTL:      12 * time.Hour,
	}
}
