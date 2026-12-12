package ai

import (
	"context"
	"errors"
	"fmt"
	"gorm.io/gorm"
	"net/url"
	"os"
	"strconv"
	"strings"
)

const (
	maxAPIBaseURLBytes = 2048
	maxAPIKeyBytes     = 2048
	maxModelBytes      = 120
	// defaultEmbeddingModel matches the Zhipu OpenAI-compatible endpoint;
	// override with AI_EMBEDDING_MODEL when the provider changes.
	defaultEmbeddingModel = "embedding-3"
)

// Configuration resolves server-defined presets from the environment and
// persists only the selected preset ID. API keys stay outside the database,
// backups and browser responses.
type Configuration struct{ db *gorm.DB }

func NewConfiguration(databases ...*gorm.DB) *Configuration {
	c := &Configuration{}
	if len(databases) > 0 {
		c.db = databases[0]
	}
	return c
}

func (configuration *Configuration) Settings(ctx context.Context) (Settings, error) {
	return configuration.selectedSettings(ctx)
}

func environmentSettings() (Settings, error) {
	enabled, err := boolEnv("AI_ENABLED", false)
	if err != nil {
		return Settings{}, err
	}
	settings := Settings{
		Enabled: enabled, APIBaseURL: strings.TrimSpace(os.Getenv("AI_API_BASE_URL")),
		APIKey: strings.TrimSpace(os.Getenv("AI_API_KEY")), Model: strings.TrimSpace(os.Getenv("AI_MODEL")),
		EmbeddingModel: embeddingModelEnv(),
	}
	if err := ValidateSettings(settings); err != nil {
		return Settings{}, err
	}
	return settings, nil
}

func ValidateSettings(settings Settings) error {
	if len(settings.APIBaseURL) > maxAPIBaseURLBytes {
		return errors.New("AI API base URL is too long")
	}
	if len(settings.APIKey) > maxAPIKeyBytes {
		return errors.New("AI API key is too long")
	}
	if len(settings.Model) > maxModelBytes {
		return errors.New("AI model name is too long")
	}
	if len(settings.EmbeddingModel) > maxModelBytes {
		return errors.New("AI embedding model name is too long")
	}
	if !settings.Enabled {
		return nil
	}
	if strings.TrimSpace(settings.Model) == "" {
		return errors.New("AI model name must not be empty when AI is enabled")
	}
	if strings.TrimSpace(settings.APIKey) == "" {
		return errors.New("AI API key must not be empty when AI is enabled")
	}
	parsed, err := url.Parse(strings.TrimSpace(settings.APIBaseURL))
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" {
		return errors.New("AI API base URL must be a complete http or https URL when AI is enabled")
	}
	return nil
}

func embeddingModelEnv() string {
	value := strings.TrimSpace(os.Getenv("AI_EMBEDDING_MODEL"))
	if value == "" {
		return defaultEmbeddingModel
	}
	return value
}

func boolEnv(key string, fallback bool) (bool, error) {
	raw := strings.TrimSpace(os.Getenv(key))
	if raw == "" {
		return fallback, nil
	}
	value, err := strconv.ParseBool(raw)
	if err != nil {
		return false, fmt.Errorf("parse %s: %w", key, err)
	}
	return value, nil
}
