package ai

import (
	"context"
	"testing"
)

func TestConfigurationReadsOnlyEnvironmentSettings(t *testing.T) {
	t.Setenv("AI_ENABLED", "true")
	t.Setenv("AI_API_BASE_URL", "https://teacher.example/v1/chat/completions")
	t.Setenv("AI_API_KEY", "environment-key")
	t.Setenv("AI_MODEL", "teacher-model")

	settings, err := NewConfiguration().Settings(context.Background())
	if err != nil {
		t.Fatalf("load environment settings: %v", err)
	}
	if !settings.Enabled || settings.APIBaseURL != "https://teacher.example/v1/chat/completions" ||
		settings.APIKey != "environment-key" || settings.Model != "teacher-model" {
		t.Fatalf("unexpected environment settings: %#v", settings)
	}
}

func TestConfigurationRejectsEnabledConfigurationWithoutKey(t *testing.T) {
	t.Setenv("AI_ENABLED", "true")
	t.Setenv("AI_API_BASE_URL", "https://ai.example/v1/chat/completions")
	t.Setenv("AI_MODEL", "model")
	t.Setenv("AI_API_KEY", "")
	if _, err := NewConfiguration().Settings(context.Background()); err == nil {
		t.Fatal("expected an enabled configuration without an API key to be rejected")
	}
}
