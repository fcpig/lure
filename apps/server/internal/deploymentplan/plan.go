// Package deploymentplan owns the small, deterministic contract between AI
// question authoring and the Sealos runtime. The model may suggest only a
// difficulty, access mode and one audited runtime template; Go derives every
// image and billable/runtime value from a fixed allow-list.
package deploymentplan

import "strings"

const (
	DifficultyEasy   = "easy"
	DifficultyMedium = "medium"
	DifficultyHard   = "hard"

	AccessShared  = "shared"
	AccessPrivate = "private"

	Duration39Minutes = "thirty_nine_minutes"
	Duration59Minutes = "fifty_nine_minutes"
	Duration89Minutes = "eighty_nine_minutes"

	ImagePending      = "pending"
	ImageReady        = "ready"
	RuntimeStaticHTML = "static_html_nginx"
	RuntimeBasicWeb   = "basic_web_python"
	// RuntimeCustomImage runs the teacher-supplied image as-is. The platform
	// still owns the port, resource limits, network policy and LURE_FLAG
	// injection; it never accepts a browser-provided command or pod spec.
	RuntimeCustomImage = "custom_image"
	// RuntimeFileDownload is a fixed Python download page.  It never runs
	// question-provided code; Lure serves the private attachment after the
	// page's per-instance download guard has admitted the request.
	RuntimeFileDownload = "file_download_python"
)

// Suggestion is the only deployment input an AI response is allowed to
// influence. Normalize turns it into a complete, bounded Plan.
type Suggestion struct {
	Difficulty      string `json:"difficulty"`
	AccessMode      string `json:"accessMode"`
	RuntimeTemplate string `json:"runtimeTemplate"`
}

// Ready returns the same bounded plan after the fixed runtime image and HTML
// asset have been prepared by Go. It does not accept any new model-controlled
// resource values.
func Ready(suggestion Suggestion) Plan {
	plan := Normalize(suggestion)
	plan.ImageStatus = ImageReady
	plan.Deployable = true
	return plan
}

// Restore rehydrates a stored plan without allowing arbitrary resource data
// from old rows or browser requests to bypass Normalize.
func Restore(stored Plan) Plan {
	if stored.Deployable && stored.ImageStatus == ImageReady {
		return Ready(Suggestion{Difficulty: stored.Difficulty, AccessMode: stored.AccessMode, RuntimeTemplate: stored.RuntimeTemplate})
	}
	return Normalize(Suggestion{Difficulty: stored.Difficulty, AccessMode: stored.AccessMode, RuntimeTemplate: stored.RuntimeTemplate})
}

type Plan struct {
	Difficulty             string `json:"difficulty"`
	AccessMode             string `json:"accessMode"`
	DurationPreset         string `json:"durationPreset"`
	DisplayDurationMinutes int    `json:"displayDurationMinutes"`
	RuntimeDurationMinutes int    `json:"runtimeDurationMinutes"`
	ResourceTier           string `json:"resourceTier"`
	CPUDeciCores           int    `json:"cpuDeciCores"`
	MemoryMB               int    `json:"memoryMb"`
	RuntimeTemplate        string `json:"runtimeTemplate"`
	ImageStatus            string `json:"imageStatus"`
	Deployable             bool   `json:"deployable"`
}

// Normalize deliberately ignores model-provided CPU, memory and lifetime.
// The three fixed presets match the resource units exposed by Sealos and are
// intentionally modest for the platform's introductory challenge catalog.
func Normalize(suggestion Suggestion) Plan {
	difficulty := normalizeDifficulty(suggestion.Difficulty)
	accessMode := normalizeAccessMode(suggestion.AccessMode)
	runtimeTemplate := normalizeRuntimeTemplate(suggestion.RuntimeTemplate)
	plan := Plan{
		Difficulty: difficulty, AccessMode: accessMode,
		RuntimeTemplate: runtimeTemplate, ImageStatus: ImagePending, Deployable: false,
	}
	switch difficulty {
	case DifficultyMedium:
		plan.DurationPreset, plan.DisplayDurationMinutes, plan.RuntimeDurationMinutes = Duration59Minutes, 59, 59
		plan.ResourceTier, plan.CPUDeciCores, plan.MemoryMB = "standard", 2, 256
	case DifficultyHard:
		plan.DurationPreset, plan.DisplayDurationMinutes, plan.RuntimeDurationMinutes = Duration89Minutes, 89, 89
		plan.ResourceTier, plan.CPUDeciCores, plan.MemoryMB = "large", 5, 512
	default:
		plan.DurationPreset, plan.DisplayDurationMinutes, plan.RuntimeDurationMinutes = Duration39Minutes, 39, 39
		plan.ResourceTier, plan.CPUDeciCores, plan.MemoryMB = "small", 1, 128
	}
	return plan
}

func normalizeRuntimeTemplate(value string) string {
	if strings.EqualFold(strings.TrimSpace(value), RuntimeBasicWeb) {
		return RuntimeBasicWeb
	}
	return RuntimeStaticHTML
}

func normalizeDifficulty(value string) string {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case DifficultyMedium:
		return DifficultyMedium
	case DifficultyHard:
		return DifficultyHard
	default:
		return DifficultyEasy
	}
}

func normalizeAccessMode(value string) string {
	if strings.EqualFold(strings.TrimSpace(value), AccessShared) {
		return AccessShared
	}
	return AccessPrivate
}
