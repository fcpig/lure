package database

import (
	"fmt"
	"testing"
	"time"

	"lure.local/server/internal/config"
	"lure.local/server/internal/model"
)

func TestSeedInitialRecordsDoesNotPersistAIConfiguration(t *testing.T) {
	store := NewTestStore(t)
	if err := store.SeedTestData(TestAccountPassword); err != nil {
		t.Fatalf("seed test data: %v", err)
	}
	if err := store.SeedInitialRecords(); err != nil {
		t.Fatalf("seed initial records: %v", err)
	}

	var settings int64
	if err := store.ORM.Model(&model.SystemSetting{}).Where("key LIKE ?", "ai.%").Count(&settings).Error; err != nil {
		t.Fatalf("count persisted AI settings: %v", err)
	}
	if settings != 0 {
		t.Fatalf("persisted AI settings = %d, want none", settings)
	}

	var student01 model.User
	if err := store.ORM.First(&student01, "username = ?", "student01").Error; err != nil {
		t.Fatalf("read student01: %v", err)
	}
	var student01Progress int64
	if err := store.ORM.Model(&model.StudentChallengeProgress{}).Where("student_id = ?", student01.ID).Count(&student01Progress).Error; err != nil {
		t.Fatalf("count student01 progress: %v", err)
	}
	if student01Progress != 0 {
		t.Fatalf("student01 progress = %d, want 0", student01Progress)
	}

	for index := 2; index <= 55; index++ {
		var student model.User
		username := fmt.Sprintf("student%02d", index)
		if err := store.ORM.First(&student, "username = ?", username).Error; err != nil {
			t.Fatalf("read %s: %v", username, err)
		}
		var progressCount int64
		if err := store.ORM.Model(&model.StudentChallengeProgress{}).Where("student_id = ? AND status = ?", student.ID, model.ProgressSolved).Count(&progressCount).Error; err != nil {
			t.Fatalf("count %s progress: %v", username, err)
		}
		want := int64(1 + (index*7+3)%3)
		if progressCount != want {
			t.Errorf("%s solved progress = %d, want %d", username, progressCount, want)
		}
	}

	if err := store.SeedInitialRecords(); err != nil {
		t.Fatalf("seed initial records second time: %v", err)
	}
	var totalProgress int64
	if err := store.ORM.Model(&model.StudentChallengeProgress{}).Count(&totalProgress).Error; err != nil {
		t.Fatalf("count progress after reseed: %v", err)
	}
	if totalProgress == 0 {
		t.Fatal("reseed removed all progress")
	}
	var correct, recent int64
	if err := store.ORM.Model(&model.Submission{}).Where("result = ?", model.SubmissionCorrect).Count(&correct).Error; err != nil || correct != totalProgress {
		t.Fatalf("expected one correct submission per demo solve: got %d for %d (%v)", correct, totalProgress, err)
	}
	if err := store.ORM.Model(&model.StudentChallengeProgress{}).Where("solved_at BETWEEN ? AND ? AND created_at < solved_at", time.Now().AddDate(0, 0, -14), time.Now()).Count(&recent).Error; err != nil || recent != totalProgress {
		t.Fatalf("expected recent, ordered timestamps: %d of %d (%v)", recent, totalProgress, err)
	}
	var trainings []model.Training
	if err := store.ORM.Where("title LIKE ?", "第 % 班基础题单").Find(&trainings).Error; err != nil {
		t.Fatalf("list seeded trainings: %v", err)
	}
	for _, training := range trainings {
		if err := store.ORM.Model(&model.TrainingChallenge{}).Where("training_id = ?", training.ID).Count(&totalProgress).Error; err != nil {
			t.Fatalf("count training challenges for %s: %v", training.Title, err)
		}
		if totalProgress != 3 {
			t.Fatalf("training %s challenge count = %d, want 3", training.Title, totalProgress)
		}
	}
}

func TestSeedInitialRecordsRequiresDemoData(t *testing.T) {
	store := NewTestStore(t)
	if err := store.ORM.Where("title LIKE ?", "第 % 班基础题单").Delete(&model.Training{}).Error; err != nil {
		t.Fatalf("remove fixed trainings: %v", err)
	}
	if err := store.SeedInitialRecords(); err == nil {
		t.Fatal("seed initial records succeeded without demo trainings")
	}
}

func TestSeedTestDataIsIdempotent(t *testing.T) {
	dsn := fmt.Sprintf("file:%s?mode=memory&cache=shared", t.Name())
	store, err := Open(config.DatabaseConfig{Driver: "sqlite", DSN: dsn})
	if err != nil {
		t.Fatalf("open database: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })
	if err := store.Migrate(); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	var count int64
	if err := store.ORM.Model(&model.User{}).Where("username IN ?", []string{"teacher01", "student01"}).Count(&count).Error; err != nil || count != 0 {
		t.Fatalf("unexpected automatic demo accounts: %d, error: %v", count, err)
	}
	if err := store.SeedTestData(TestAccountPassword); err != nil {
		t.Fatalf("first seed: %v", err)
	}
	if err := store.Migrate(); err != nil {
		t.Fatalf("migrate existing seeded database: %v", err)
	}
	if err := store.SeedTestData(TestAccountPassword); err != nil {
		t.Fatalf("second seed: %v", err)
	}

	if err := store.ORM.Model(&model.User{}).Where("disabled = ?", false).Count(&count).Error; err != nil {
		t.Fatalf("count users: %v", err)
	}
	if count != 58 {
		t.Fatalf("active user count = %d, want 58", count)
	}
	if err := store.ORM.Model(&model.Class{}).Count(&count).Error; err != nil {
		t.Fatalf("count classes: %v", err)
	}
	if count != 6 {
		t.Fatalf("class count = %d, want 6", count)
	}
	for teacherIndex := 1; teacherIndex <= 3; teacherIndex++ {
		var teacher model.User
		if err := store.ORM.Where("username = ?", fmt.Sprintf("teacher%02d", teacherIndex)).First(&teacher).Error; err != nil {
			t.Fatalf("find teacher %d: %v", teacherIndex, err)
		}
		if err := store.ORM.Model(&model.Class{}).Where("owner_id = ?", teacher.ID).Count(&count).Error; err != nil {
			t.Fatalf("count teacher %d classes: %v", teacherIndex, err)
		}
		if count != 2 {
			t.Fatalf("teacher %d class count = %d, want 2", teacherIndex, count)
		}
	}
	if err := store.ORM.Model(&model.ClassMembership{}).Count(&count).Error; err != nil {
		t.Fatalf("count memberships: %v", err)
	}
	if count != 55 {
		t.Fatalf("membership count = %d, want 55", count)
	}
	var duplicateCount int64
	if err := store.ORM.Model(&model.ClassMembership{}).Select("user_id").Group("user_id").Having("COUNT(*) > 1").Count(&duplicateCount).Error; err != nil {
		t.Fatalf("count duplicate student memberships: %v", err)
	}
	if duplicateCount != 0 {
		t.Fatalf("duplicate student memberships = %d, want 0", duplicateCount)
	}
}
