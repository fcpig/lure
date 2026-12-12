package ai

import (
	"context"

	"lure.local/server/internal/model"
)

// learningStatistics contains only deterministic progress data used by the
// daily learning-plan task. It intentionally excludes chat text and inferred
// learner labels.
type learningStatistics struct {
	SolvedCount       int                    `json:"solvedCount"`
	AttemptCount      int                    `json:"attemptCount"`
	PeerAverageSolved float64                `json:"peerAverageSolved"`
	Categories        []learningCategoryStat `json:"categories"`
}

type learningCategoryStat struct {
	Category  string `json:"category"`
	Attempted int    `json:"attempted"`
	Solved    int    `json:"solved"`
}

func (service *Service) buildLearningStatistics(ctx context.Context, studentID string) (learningStatistics, error) {
	db := service.db.WithContext(ctx)
	statistics := learningStatistics{Categories: []learningCategoryStat{}}
	var categories []learningCategoryStat
	if err := db.Table("student_challenge_progresses AS progress").
		Select("revisions.category AS category, COUNT(*) AS attempted, SUM(CASE WHEN progress.status = ? THEN 1 ELSE 0 END) AS solved", model.ProgressSolved).
		Joins("JOIN training_challenges AS links ON links.id = progress.training_challenge_id").
		Joins("JOIN challenge_revisions AS revisions ON revisions.id = links.challenge_revision_id").
		Where("progress.student_id = ?", studentID).
		Group("revisions.category").Order("revisions.category ASC").Scan(&categories).Error; err != nil {
		return learningStatistics{}, err
	}
	statistics.Categories = categories
	for _, category := range categories {
		statistics.AttemptCount += category.Attempted
		statistics.SolvedCount += category.Solved
	}
	type peerSummary struct{ Solved, StudentCount int }
	var peer peerSummary
	if err := db.Table("class_memberships AS memberships").
		Select(`COUNT(DISTINCT CASE WHEN progress.status = ? THEN progress.id END) AS solved, COUNT(DISTINCT memberships.user_id) AS student_count`, model.ProgressSolved).
		Joins("JOIN trainings ON trainings.class_id = memberships.class_id").
		Joins("JOIN training_challenges AS links ON links.training_id = trainings.id").
		Joins("LEFT JOIN student_challenge_progresses AS progress ON progress.training_challenge_id = links.id AND progress.student_id = memberships.user_id").
		Where("memberships.class_id IN (?)", db.Model(&model.ClassMembership{}).Select("class_id").Where("user_id = ?", studentID)).
		Scan(&peer).Error; err != nil {
		return learningStatistics{}, err
	}
	if peer.StudentCount > 0 {
		statistics.PeerAverageSolved = float64(peer.Solved) / float64(peer.StudentCount)
	}
	return statistics, nil
}
