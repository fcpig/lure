// Package challengeruntime defines the small, audited data contract used by
// AI-generated server-side exercises. AI supplies only these labels and
// instructions; executable code, images, routes and Flag handling stay fixed.
package challengeruntime

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"regexp"
	"strings"
	"unicode/utf8"
)

const (
	SchemaVersion = "1.0"

	TemplateIDOR             = "idor"
	TemplateSQLInjection     = "sql_injection"
	TemplateMethodBypass     = "method_bypass"
	TemplateWeakPassword     = "weak_password"
	TemplateDebugDisclosure  = "debug_disclosure"
	TemplateBackupDisclosure = "backup_disclosure"
	TemplateOverlayBypass    = "overlay_bypass"

	FileName = "scenario.json"
)

var flagLikePattern = regexp.MustCompile(`(?i)(?:flag\s*\{|lure_flag|\{\{\s*flag\s*\}\})`)

type Scenario struct {
	SchemaVersion string `json:"schemaVersion"`
	Template      string `json:"template"`
	Title         string `json:"title"`
	Background    string `json:"background"`
	Task          string `json:"task"`
	Hint          string `json:"hint"`
	VisibleLabel  string `json:"visibleLabel"`
	HiddenLabel   string `json:"hiddenLabel"`
}

// Normalize validates model or browser supplied JSON and returns a canonical
// representation. Unknown fields are rejected so the data contract cannot
// quietly grow into executable configuration.
func Normalize(raw string) (string, Scenario, error) {
	if len(raw) == 0 || len(raw) > 16*1024 || !utf8.ValidString(raw) {
		return "", Scenario{}, errors.New("invalid scenario size or encoding")
	}
	decoder := json.NewDecoder(bytes.NewBufferString(raw))
	decoder.DisallowUnknownFields()
	var scenario Scenario
	if err := decoder.Decode(&scenario); err != nil {
		return "", Scenario{}, err
	}
	if err := ensureJSONEOF(decoder); err != nil {
		return "", Scenario{}, err
	}
	scenario.SchemaVersion = strings.TrimSpace(scenario.SchemaVersion)
	scenario.Template = strings.TrimSpace(scenario.Template)
	scenario.Title = strings.TrimSpace(scenario.Title)
	scenario.Background = strings.TrimSpace(scenario.Background)
	scenario.Task = strings.TrimSpace(scenario.Task)
	scenario.Hint = strings.TrimSpace(scenario.Hint)
	scenario.VisibleLabel = strings.TrimSpace(scenario.VisibleLabel)
	scenario.HiddenLabel = strings.TrimSpace(scenario.HiddenLabel)
	if scenario.SchemaVersion != SchemaVersion || !supportedTemplate(scenario.Template) {
		return "", Scenario{}, errors.New("unsupported scenario schema or template")
	}
	for _, field := range []struct {
		value string
		max   int
	}{
		{scenario.Title, 120}, {scenario.Background, 240}, {scenario.Task, 320}, {scenario.Hint, 240},
		{scenario.VisibleLabel, 80}, {scenario.HiddenLabel, 80},
	} {
		if field.value == "" || len([]rune(field.value)) > field.max || flagLikePattern.MatchString(field.value) || strings.ContainsAny(field.value, "<>") {
			return "", Scenario{}, errors.New("invalid scenario text")
		}
	}
	encoded, err := json.Marshal(scenario)
	if err != nil {
		return "", Scenario{}, err
	}
	return string(encoded), scenario, nil
}

func supportedTemplate(value string) bool {
	switch value {
	case TemplateIDOR, TemplateSQLInjection, TemplateMethodBypass, TemplateWeakPassword, TemplateDebugDisclosure, TemplateBackupDisclosure, TemplateOverlayBypass:
		return true
	default:
		return false
	}
}

func ensureJSONEOF(decoder *json.Decoder) error {
	var extra any
	if err := decoder.Decode(&extra); errors.Is(err, io.EOF) {
		return nil
	} else if err != nil {
		return err
	}
	return errors.New("multiple JSON values")
}
