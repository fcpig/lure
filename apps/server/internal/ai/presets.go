package ai

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"regexp"
	"strings"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"lure.local/server/internal/audit"
	"lure.local/server/internal/model"
)

type ModelPreset struct {
	ID             string `json:"id"`
	Name           string `json:"name"`
	Model          string `json:"model"`
	APIBaseURL     string `json:"apiBaseUrl"`
	APIKeyEnv      string `json:"apiKeyEnv"`
	EmbeddingModel string `json:"embeddingModel"`
}

type PresetOption struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Model     string `json:"model"`
	Available bool   `json:"available"`
}

func configuredPresets() ([]ModelPreset, error) {
	items := []ModelPreset{}
	if raw := strings.TrimSpace(os.Getenv("AI_MODEL_PRESETS")); raw != "" {
		if err := json.Unmarshal([]byte(raw), &items); err != nil {
			return nil, ErrConfiguration
		}
	}
	seen := map[string]bool{"default": true}
	validID := regexp.MustCompile(`^[a-zA-Z0-9_-]{1,64}$`)
	for _, p := range items {
		if seen[p.ID] || !validID.MatchString(p.ID) || strings.TrimSpace(p.Name) == "" || len(p.Name) > 120 {
			return nil, ErrConfiguration
		}
		seen[p.ID] = true
	}
	return items, nil
}

func presetSettings(p ModelPreset) Settings {
	return Settings{Enabled: true, APIBaseURL: p.APIBaseURL, Model: p.Model, APIKey: os.Getenv(p.APIKeyEnv), EmbeddingModel: p.EmbeddingModel}
}

func (c *Configuration) selection(ctx context.Context) (string, error) {
	if c.db == nil {
		return "default", nil
	}
	var selection model.AIModelSelection
	err := c.db.WithContext(ctx).First(&selection, 1).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return "default", nil
	}
	return selection.PresetID, err
}

func (c *Configuration) settingsFor(id string) (Settings, error) {
	if id == "default" {
		return environmentSettings()
	}
	presets, err := configuredPresets()
	if err != nil {
		return Settings{}, err
	}
	for _, p := range presets {
		if p.ID == id {
			s := presetSettings(p)
			return s, ValidateSettings(s)
		}
	}
	return Settings{}, ErrConfiguration
}

func (c *Configuration) selectedSettings(ctx context.Context) (Settings, error) {
	id, err := c.selection(ctx)
	if err != nil {
		return Settings{}, err
	}
	return c.settingsFor(id)
}

func (c *Configuration) Presets(ctx context.Context) ([]PresetOption, string, error) {
	id, err := c.selection(ctx)
	if err != nil {
		return nil, "", err
	}
	base, baseErr := environmentSettings()
	options := []PresetOption{{ID: "default", Name: "默认模型", Model: base.Model, Available: baseErr == nil && base.Enabled}}
	presets, err := configuredPresets()
	if err != nil {
		return nil, "", err
	}
	for _, p := range presets {
		options = append(options, PresetOption{ID: p.ID, Name: p.Name, Model: p.Model, Available: ValidateSettings(presetSettings(p)) == nil})
	}
	return options, id, nil
}

func (c *Configuration) SelectPreset(ctx context.Context, actorID, id string) error {
	if c.db == nil {
		return ErrConfiguration
	}
	s, err := c.settingsFor(id)
	if err != nil || !s.Enabled {
		return ErrConfiguration
	}
	return c.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Clauses(clause.OnConflict{Columns: []clause.Column{{Name: "id"}}, DoUpdates: clause.AssignmentColumns([]string{"preset_id"})}).Create(&model.AIModelSelection{ID: 1, PresetID: id}).Error; err != nil {
			return err
		}
		return audit.Record(ctx, tx, &actorID, "admin.ai.select", "ai", "", id)
	})
}
