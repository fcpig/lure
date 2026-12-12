package learning

import (
	"context"
	"testing"
	"time"

	"lure.local/server/internal/database"
	"lure.local/server/internal/model"
)

func TestOverviewUsesTheSameScoredProgressAndOnlyRecommendsOpenTrainings(t *testing.T) {
	store := database.NewTestStore(t)
	teacher := database.MustCreateUser(t, store.ORM, "learning_teacher", model.RoleTeacher)
	student := database.MustCreateUser(t, store.ORM, "learning_student", model.RoleStudent)
	class := database.MustCreateClass(t, store.ORM, teacher.ID, "学习一致性", "")
	database.MustAddClassMember(t, store.ORM, class.ID, student.ID)
	challenge := database.MustCreateChallenge(t, store.ORM, teacher.ID, "一致性题目", "web")
	revision := database.MustCreateRevision(t, store.ORM, challenge.ID, teacher.ID, "flag{done}", model.ChallengeTypeURL)
	now := time.Date(2026, 8, 20, 12, 0, 0, 0, time.UTC)
	open := now.Add(-time.Hour)
	deadline := now.Add(time.Hour)
	training := database.MustCreateTraining(t, store.ORM, teacher.ID, class.ID, "当前题单", &open, &deadline, model.TrainingPublished)
	link := database.MustAddTrainingChallenge(t, store.ORM, training.ID, revision.ID, 150, 1)
	solvedAt := now.Add(-10 * time.Minute)
	progress := model.StudentChallengeProgress{StudentID: student.ID, TrainingChallengeID: link.ID, Status: model.ProgressSolved, SolvedAt: &solvedAt}
	if err := store.ORM.Create(&progress).Error; err != nil {
		t.Fatal(err)
	}
	if err := store.ORM.Create(&model.StudentPracticeEvidence{
		StudentID: student.ID, ChallengeRevisionID: revision.ID, Source: "free_practice", SolvedAt: solvedAt,
	}).Error; err != nil {
		t.Fatal(err)
	}

	futureOpen := now.Add(time.Hour)
	futureDeadline := now.Add(2 * time.Hour)
	future := database.MustCreateTraining(t, store.ORM, teacher.ID, class.ID, "未来题单", &futureOpen, &futureDeadline, model.TrainingPublished)
	database.MustAddTrainingChallenge(t, store.ORM, future.ID, revision.ID, 90, 1)

	service := NewService(store.ORM)
	service.now = func() time.Time { return now }
	overview, err := service.Overview(context.Background(), student)
	if err != nil {
		t.Fatal(err)
	}
	if overview.SolvedCount != 2 || overview.IndependentSolvedCount != 1 || overview.AttemptedCount != 1 {
		t.Fatalf("overview totals mismatch: %#v", overview)
	}
	if len(overview.NextChallenges) != 0 {
		t.Fatalf("future training leaked into recommendations: %#v", overview.NextChallenges)
	}
}
