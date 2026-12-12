package training

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"lure.local/server/internal/config"
	"lure.local/server/internal/database"
	"lure.local/server/internal/flags"
	"lure.local/server/internal/model"
)

type fixture struct {
	service  *Service
	store    *database.Store
	teacher  model.User
	student  model.User
	training model.Training
}

func newFixture(t *testing.T) fixture {
	t.Helper()
	dsn := fmt.Sprintf("file:%s?mode=memory&cache=shared&_pragma=foreign_keys(1)", strings.ReplaceAll(t.Name(), "/", "_"))
	store, err := database.Open(config.DatabaseConfig{Driver: "sqlite", DSN: dsn})
	if err != nil {
		t.Fatalf("open database: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })
	if err := store.Migrate(); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	teacher := model.User{Username: "t1", Email: "t1@example.com", PasswordHash: "x", Role: model.RoleTeacher}
	student := model.User{Username: "s1", Email: "s1@example.com", PasswordHash: "x", Role: model.RoleStudent}
	if err := store.ORM.Create(&teacher).Error; err != nil {
		t.Fatalf("teacher: %v", err)
	}
	if err := store.ORM.Create(&student).Error; err != nil {
		t.Fatalf("student: %v", err)
	}
	class := model.Class{Name: "c1", OwnerID: teacher.ID}
	if err := store.ORM.Create(&class).Error; err != nil {
		t.Fatalf("class: %v", err)
	}
	if err := store.ORM.Create(&model.ClassMembership{ClassID: class.ID, UserID: student.ID, Role: model.RoleStudent}).Error; err != nil {
		t.Fatalf("membership: %v", err)
	}
	training := model.Training{ClassID: class.ID, Title: "编排测试", Status: model.TrainingPublished}
	if err := store.ORM.Create(&training).Error; err != nil {
		t.Fatalf("training: %v", err)
	}
	return fixture{service: NewService(store.ORM), store: store, teacher: teacher, student: student, training: training}
}

func (f fixture) publishedRevision(t *testing.T, title string) model.ChallengeRevision {
	t.Helper()
	item := model.Challenge{OwnerID: f.teacher.ID, SystemOwned: true}
	if err := f.store.ORM.Create(&item).Error; err != nil {
		t.Fatalf("challenge: %v", err)
	}
	revision := model.ChallengeRevision{
		ChallengeID: item.ID, Version: 1, Title: title, Description: "d", Category: "Web",
		Type: model.ChallengeTypeURL, Difficulty: "easy", Status: model.RevisionPublished,
		AccessURL: "https://challenge.example.test/",
	}
	if err := f.store.ORM.Create(&revision).Error; err != nil {
		t.Fatalf("revision: %v", err)
	}
	challengeFlag := model.ChallengeFlag{RevisionID: revision.ID, Code: "flag", Name: "最终 Flag",
		Description: "完成题目", AnswerHash: flags.Hash("flag{x}"), Position: 1, Final: true}
	if err := f.store.ORM.Create(&challengeFlag).Error; err != nil {
		t.Fatalf("flag: %v", err)
	}
	if err := f.store.ORM.Model(&item).Update("current_revision_id", revision.ID).Error; err != nil {
		t.Fatalf("current revision: %v", err)
	}
	return revision
}

func TestRemoveChallengeBlockedByProgress(t *testing.T) {
	f := newFixture(t)
	revision := f.publishedRevision(t, "题一")
	item, err := f.service.AddChallenge(context.Background(), f.teacher, f.training.ID, revision.ChallengeID, 0)
	if err != nil {
		t.Fatalf("add: %v", err)
	}
	progress := model.StudentChallengeProgress{
		StudentID: f.student.ID, TrainingChallengeID: item.ID, Status: model.ProgressPending,
	}
	if err := f.store.ORM.Create(&progress).Error; err != nil {
		t.Fatalf("progress: %v", err)
	}
	if err := f.service.RemoveChallenge(context.Background(), f.teacher, f.training.ID, item.ID); err != ErrConflict {
		t.Fatalf("remove err = %v, want conflict", err)
	}
}

func TestUpdateChallengeSwapsPositions(t *testing.T) {
	f := newFixture(t)
	first, err := f.service.AddChallenge(context.Background(), f.teacher, f.training.ID, f.publishedRevision(t, "题一").ChallengeID, 0)
	if err != nil {
		t.Fatalf("add first: %v", err)
	}
	second, err := f.service.AddChallenge(context.Background(), f.teacher, f.training.ID, f.publishedRevision(t, "题二").ChallengeID, 0)
	if err != nil {
		t.Fatalf("add second: %v", err)
	}
	if first.Position != 1 || second.Position != 2 {
		t.Fatalf("positions = %d,%d", first.Position, second.Position)
	}
	target := 1
	if err := f.service.UpdateChallenge(context.Background(), f.teacher, f.training.ID, second.ID, &target); err != nil {
		t.Fatalf("swap: %v", err)
	}
	items, err := f.service.ListChallenges(context.Background(), f.teacher, f.training.ID)
	if err != nil || len(items) != 2 {
		t.Fatalf("list: %v", err)
	}
	if items[0].ID != second.ID || items[0].Position != 1 || items[1].ID != first.ID || items[1].Position != 2 {
		t.Fatalf("swap result wrong: %#v", items)
	}
}

func TestStudentChallengeURLOnlyVisibleDuringOpenWindow(t *testing.T) {
	f := newFixture(t)
	if _, err := f.service.AddChallenge(context.Background(), f.teacher, f.training.ID, f.publishedRevision(t, "题一").ChallengeID, 0); err != nil {
		t.Fatal(err)
	}
	future := time.Now().Add(time.Hour)
	if err := f.store.ORM.Model(&model.Training{}).Where("id = ?", f.training.ID).Update("open_at", future).Error; err != nil {
		t.Fatal(err)
	}
	items, err := f.service.ListChallenges(context.Background(), f.student, f.training.ID)
	if err != nil || len(items) != 1 {
		t.Fatalf("upcoming list = %#v, err = %v", items, err)
	}
	if items[0].AccessURL != "" {
		t.Fatalf("upcoming training leaked access URL: %q", items[0].AccessURL)
	}
	past := time.Now().Add(-time.Hour)
	if err := f.store.ORM.Model(&model.Training{}).Where("id = ?", f.training.ID).Updates(map[string]any{"open_at": nil, "deadline": past}).Error; err != nil {
		t.Fatal(err)
	}
	items, err = f.service.ListChallenges(context.Background(), f.student, f.training.ID)
	if err != nil || len(items) != 1 || items[0].AccessURL != "" {
		t.Fatalf("closed training list = %#v, err = %v", items, err)
	}
}

func TestStudentCannotSeeDraftTrainingBoard(t *testing.T) {
	f := newFixture(t)
	if err := f.store.ORM.Model(&model.Training{}).Where("id = ?", f.training.ID).
		Update("status", model.TrainingDraft).Error; err != nil {
		t.Fatalf("draft: %v", err)
	}
	if _, err := f.service.ListChallenges(context.Background(), f.student, f.training.ID); err != ErrNotFound {
		t.Fatalf("student draft board err = %v, want not found", err)
	}
}
