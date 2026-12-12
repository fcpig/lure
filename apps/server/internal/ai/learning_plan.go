package ai

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"gorm.io/gorm"
	"lure.local/server/internal/audit"
	"lure.local/server/internal/model"
)

type learningPlanChallenge struct {
	Category   string `json:"category"`
	Difficulty string `json:"difficulty"`
}

type learningPlanEvidence struct {
	Profile             learningProfileEvidence `json:"profile"`
	LearningStatistics  learningStatistics      `json:"learningStatistics"`
	RecentChallenges    []learningPlanHistory   `json:"recentChallenges"`
	AvailableChallenges []learningPlanChallenge `json:"availableChallenges"`
}

type learningProfileEvidence struct {
	Summary     string   `json:"summary"`
	FocusAreas  []string `json:"focusAreas"`
	Goals       []string `json:"goals"`
	Preferences []string `json:"preferences"`
}

type learningPlanHistory struct {
	Category       string     `json:"category"`
	Difficulty     string     `json:"difficulty"`
	Status         string     `json:"status"`
	LastActivityAt time.Time  `json:"lastActivityAt"`
	SolvedAt       *time.Time `json:"solvedAt,omitempty"`
}

// RequestLearningPlan reuses a plan until the maintained profile changes.
// The model call is asynchronous; repeatedly opening the page never creates
// another plan for the same profile version.
func (service *Service) RequestLearningPlan(ctx context.Context, actor model.User) (model.AIReport, error) {
	if err := service.ensureEnabled(ctx); err != nil {
		return model.AIReport{}, err
	}
	if actor.Role != model.RoleStudent {
		return model.AIReport{}, ErrForbidden
	}
	var profile model.StudentLearningProfile
	if err := service.db.WithContext(ctx).First(&profile, "student_id = ?", actor.ID).Error; err != nil || profile.Summary == "" {
		if err != nil {
			return model.AIReport{}, notFoundOr(err)
		}
		return model.AIReport{}, ErrInsufficientEvidence
	}
	var report model.AIReport
	err := service.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var existing model.AIReport
		err := tx.Where("kind = ? AND subject_id = ? AND profile_version = ?", model.AIReportKindLearningPlan, actor.ID, profile.Version).Order("created_at DESC").First(&existing).Error
		switch {
		case err == nil:
			report = existing
			return nil
		case errors.Is(err, gorm.ErrRecordNotFound):
		default:
			return err
		}
		report = model.AIReport{Kind: model.AIReportKindLearningPlan, SubjectID: actor.ID, ProfileVersion: profile.Version, Status: model.AIReportPending}
		if err := tx.Create(&report).Error; err != nil {
			return err
		}
		return audit.Record(ctx, tx, &actor.ID, "ai.learning_plan_request", "ai_report", report.ID, "profile")
	})
	if err == nil {
		service.wakeWorker()
	}
	return report, err
}

func (service *Service) buildLearningPlanEvidence(ctx context.Context, studentID string) (learningPlanEvidence, error) {
	var profile model.StudentLearningProfile
	if err := service.db.WithContext(ctx).First(&profile, "student_id = ?", studentID).Error; err != nil {
		return learningPlanEvidence{}, err
	}
	statistics, err := service.buildLearningStatistics(ctx, studentID)
	if err != nil {
		return learningPlanEvidence{}, err
	}
	available := []learningPlanChallenge{}
	now := service.now()
	err = service.db.WithContext(ctx).Table("training_challenges AS links").
		Select("revisions.category, revisions.difficulty").
		Joins("JOIN trainings ON trainings.id = links.training_id").
		Joins("JOIN class_memberships AS memberships ON memberships.class_id = trainings.class_id AND memberships.user_id = ?", studentID).
		Joins("JOIN challenge_revisions AS revisions ON revisions.id = links.challenge_revision_id").
		Joins("LEFT JOIN student_challenge_progresses AS progress ON progress.training_challenge_id = links.id AND progress.student_id = ?", studentID).
		Where("trainings.status = ? AND (progress.id IS NULL OR progress.status <> ?)", model.TrainingPublished, model.ProgressSolved).
		Where("trainings.open_at IS NULL OR trainings.open_at <= ?", now).
		Where("trainings.deadline IS NULL OR trainings.deadline > ?", now).
		Order("links.position ASC").Limit(12).Scan(&available).Error
	if err != nil {
		return learningPlanEvidence{}, err
	}
	history := []learningPlanHistory{}
	err = service.db.WithContext(ctx).Table("student_challenge_progresses AS progress").
		Select(`revisions.category, revisions.difficulty, progress.status, progress.updated_at AS last_activity_at, progress.solved_at`).
		Joins("JOIN training_challenges AS links ON links.id = progress.training_challenge_id").
		Joins("JOIN challenge_revisions AS revisions ON revisions.id = links.challenge_revision_id").
		Where("progress.student_id = ?", studentID).
		Order("progress.updated_at DESC").Limit(12).Scan(&history).Error
	if err != nil {
		return learningPlanEvidence{}, err
	}
	var focus, goals, preferences []string
	_ = json.Unmarshal([]byte(profile.FocusAreasJSON), &focus)
	_ = json.Unmarshal([]byte(profile.GoalsJSON), &goals)
	_ = json.Unmarshal([]byte(profile.PreferencesJSON), &preferences)
	return learningPlanEvidence{Profile: learningProfileEvidence{Summary: profile.Summary, FocusAreas: focus, Goals: goals, Preferences: preferences}, LearningStatistics: statistics, RecentChallenges: history, AvailableChallenges: available}, nil
}
