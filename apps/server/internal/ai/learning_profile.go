package ai

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"gorm.io/gorm"
	"lure.local/server/internal/model"
)

const profileRefreshInterval = 30 * time.Minute

const learningProfilePrompt = `你是学习画像整理器。只从学生明确表达的学习目标、困惑、偏好，以及已完成训练的类别和难度中，提炼可用于后续学习建议的简短结论。
不得记录原话、个人隐私、人格判断、错误答案或未经证实的能力结论。对话是主要证据，训练完成只是辅助证据。
仅输出 JSON：{"summary":"不超过200字","focusAreas":["最多5项"],"goals":["最多3项"],"preferences":["最多3项"]}`

type profileMessage struct {
	Content   string    `json:"content"`
	CreatedAt time.Time `json:"createdAt"`
}

type profileCompletion struct {
	Category   string    `json:"category"`
	Difficulty string    `json:"difficulty"`
	SolvedAt   time.Time `json:"solvedAt"`
}

type profileInput struct {
	CurrentSummary string              `json:"currentSummary"`
	FocusAreas     []string            `json:"focusAreas"`
	Goals          []string            `json:"goals"`
	Preferences    []string            `json:"preferences"`
	NewDialogues   []profileMessage    `json:"newDialogues"`
	NewCompletions []profileCompletion `json:"newCompletions"`
}

type profileOutput struct {
	Summary     string   `json:"summary"`
	FocusAreas  []string `json:"focusAreas"`
	Goals       []string `json:"goals"`
	Preferences []string `json:"preferences"`
}

func (worker *Worker) maintainProfiles(ctx context.Context, settings Settings, force bool) error {
	var students []model.User
	if err := worker.service.db.WithContext(ctx).Where("role = ?", model.RoleStudent).Order("id ASC").Find(&students).Error; err != nil {
		return err
	}
	for _, student := range students {
		if err := worker.service.refreshLearningProfile(ctx, settings, student.ID, force); err != nil {
			// A malformed model response must not prevent other students from
			// receiving maintenance during this sweep.
			continue
		}
	}
	return nil
}

func (service *Service) refreshLearningProfile(ctx context.Context, settings Settings, studentID string, force bool) error {
	now := service.now().UTC()
	var profile model.StudentLearningProfile
	err := service.db.WithContext(ctx).First(&profile, "student_id = ?", studentID).Error
	missing := err == gorm.ErrRecordNotFound
	if err != nil && !missing {
		return err
	}
	if !force && !missing && profile.LastAttemptedAt != nil && now.Sub(*profile.LastAttemptedAt) < profileRefreshInterval {
		return nil
	}

	since := time.Time{}
	if !missing && profile.SourceUpdatedAt != nil {
		since = *profile.SourceUpdatedAt
	}
	var messages []profileMessage
	if err := service.db.WithContext(ctx).Table("chat_conversation_messages AS messages").
		Select("messages.content, messages.created_at").
		Joins("JOIN chat_conversations AS conversations ON conversations.id = messages.conversation_id").
		Where("conversations.user_id = ? AND messages.role = ? AND messages.created_at > ?", studentID, model.ChatMessageUser, since).
		Order("messages.created_at ASC, messages.id ASC").Limit(8).Scan(&messages).Error; err != nil {
		return err
	}
	var completions []profileCompletion
	if err := service.db.WithContext(ctx).Table("student_challenge_progresses AS progress").
		Select("revisions.category, revisions.difficulty, progress.solved_at").
		Joins("JOIN training_challenges AS links ON links.id = progress.training_challenge_id").
		Joins("JOIN challenge_revisions AS revisions ON revisions.id = links.challenge_revision_id").
		Where("progress.student_id = ? AND progress.solved_at IS NOT NULL AND progress.solved_at > ?", studentID, since).
		Order("progress.solved_at ASC").Limit(6).Scan(&completions).Error; err != nil {
		return err
	}
	var practiceCompletions []profileCompletion
	if err := service.db.WithContext(ctx).Table("student_practice_evidences AS evidence").
		Select("revisions.category, revisions.difficulty, evidence.solved_at").
		Joins("JOIN challenge_revisions AS revisions ON revisions.id = evidence.challenge_revision_id").
		Where("evidence.student_id = ? AND evidence.solved_at > ?", studentID, since).
		Order("evidence.solved_at ASC").Limit(6).Scan(&practiceCompletions).Error; err != nil {
		return err
	}
	completions = append(completions, practiceCompletions...)
	// A student-edited goal clears LastAttemptedAt. It is enough evidence to
	// refresh the compact summary even before a second dialogue or a completion
	// exists; ordinary idle profiles still skip provider calls.
	if len(messages) < 2 && len(completions) == 0 && !missing && profile.LastAttemptedAt != nil {
		return nil
	}

	// Record attempts before calling the provider so an outage cannot turn a
	// busy conversation into a request every worker minute.
	if missing {
		profile = model.StudentLearningProfile{StudentID: studentID, LastAttemptedAt: &now, Version: 0}
		if err := service.db.WithContext(ctx).Create(&profile).Error; err != nil {
			return err
		}
	} else if err := service.db.WithContext(ctx).Model(&profile).Update("last_attempted_at", now).Error; err != nil {
		return err
	}

	input := profileInput{CurrentSummary: profile.Summary, NewDialogues: messages, NewCompletions: completions}
	_ = json.Unmarshal([]byte(profile.FocusAreasJSON), &input.FocusAreas)
	_ = json.Unmarshal([]byte(profile.GoalsJSON), &input.Goals)
	_ = json.Unmarshal([]byte(profile.PreferencesJSON), &input.Preferences)
	raw, err := json.Marshal(input)
	if err != nil {
		return err
	}
	client, err := service.clientFactory(ctx, settings)
	if err != nil {
		return err
	}
	callCtx, cancel := context.WithTimeout(ctx, settings.Timeout())
	defer cancel()
	var response GenerationResponse
	err = service.withGenerationSlot(callCtx, func() error {
		var callErr error
		response, callErr = generateWithOneRetry(callCtx, client, GenerationRequest{Task: "student_learning_profile", Model: settings.Model, SystemPrompt: systemPrompt(learningProfilePrompt), Prompt: string(raw)})
		return callErr
	})
	if err != nil {
		return err
	}
	var output profileOutput
	content := strings.TrimSpace(strings.TrimSuffix(strings.TrimPrefix(strings.TrimSpace(response.Content), "```json"), "```"))
	if err := json.Unmarshal([]byte(content), &output); err != nil {
		return err
	}
	output.Summary = trimProfileText(output.Summary, 200)
	output.FocusAreas, output.Goals, output.Preferences = trimProfileList(output.FocusAreas, 5), trimProfileList(output.Goals, 3), trimProfileList(output.Preferences, 3)
	if output.Summary == "" {
		return ErrInvalidInput
	}
	// Each source is capped independently. Advance the shared watermark only
	// to the older source boundary, otherwise unread rows from the other source
	// could be skipped permanently when both batches contain new data.
	latest := since
	boundaries := make([]time.Time, 0, 2)
	if len(messages) > 0 {
		boundaries = append(boundaries, messages[len(messages)-1].CreatedAt)
	}
	if len(completions) > 0 {
		boundaries = append(boundaries, completions[len(completions)-1].SolvedAt)
	}
	if len(boundaries) > 0 {
		latest = boundaries[0]
		for _, boundary := range boundaries[1:] {
			if boundary.Before(latest) {
				latest = boundary
			}
		}
	} else if latest.IsZero() {
		latest = now
	}
	focus, _ := json.Marshal(output.FocusAreas)
	goals, _ := json.Marshal(output.Goals)
	preferences, _ := json.Marshal(output.Preferences)
	return service.db.WithContext(ctx).Model(&profile).Updates(map[string]any{"summary": output.Summary, "focus_areas_json": string(focus), "goals_json": string(goals), "preferences_json": string(preferences), "source_updated_at": latest, "last_attempted_at": now, "version": profile.Version + 1}).Error
}

func trimProfileText(value string, max int) string {
	value = strings.TrimSpace(value)
	runes := []rune(value)
	if len(runes) > max {
		return string(runes[:max])
	}
	return value
}
func trimProfileList(values []string, max int) []string {
	result := make([]string, 0, max)
	for _, value := range values {
		if value = trimProfileText(value, 48); value != "" {
			result = append(result, value)
			if len(result) == max {
				break
			}
		}
	}
	return result
}
