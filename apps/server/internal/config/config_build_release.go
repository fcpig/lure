//go:build release

package config

import "time"

// These values are part of the release contract and are intentionally fixed
// in the production binary. Deployment-specific values remain in .env.
func stableConfigValues() stableConfig {
	return stableConfig{
		fixed:           true,
		environment:     "production",
		shutdownTimeout: 10 * time.Second,
		databaseDriver:  "sqlite",
		sessionCookie:   "lure_session",
		sessionTTL:      12 * time.Hour,
	}
}
