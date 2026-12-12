package database

import (
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"gorm.io/gorm"
	"lure.local/server/internal/config"
	"lure.local/server/internal/flags"
	"lure.local/server/internal/model"
)

// NewTestStore creates an in-memory SQLite database for testing.
func NewTestStore(t *testing.T) *Store {
	t.Helper()
	databasePath := filepath.ToSlash(filepath.Join(t.TempDir(), "test.db"))
	dsn := fmt.Sprintf("file:%s?_pragma=foreign_keys(1)&_pragma=journal_mode(WAL)", databasePath)
	store, err := Open(config.DatabaseConfig{Driver: "sqlite", DSN: dsn})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })
	if err := store.Migrate(); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	return store
}

// MustCreateUser creates a user and fails the test on error.
func MustCreateUser(t *testing.T, db *gorm.DB, username string, role string) model.User {
	t.Helper()
	user := model.User{
		Username:     username,
		Email:        username + "@test.local",
		PasswordHash: "test",
		Role:         role,
	}
	if err := db.Create(&user).Error; err != nil {
		t.Fatalf("create user: %v", err)
	}
	return user
}

// MustCreateClass creates a class and fails the test on error.
func MustCreateClass(t *testing.T, db *gorm.DB, ownerID, name, description string) model.Class {
	t.Helper()
	class := model.Class{OwnerID: ownerID, Name: name, Description: description}
	if err := db.Create(&class).Error; err != nil {
		t.Fatalf("create class: %v", err)
	}
	return class
}

// MustAddClassMember adds a class member and fails the test on error.
func MustAddClassMember(t *testing.T, db *gorm.DB, classID, userID string) {
	t.Helper()
	if err := db.Where("user_id = ?", userID).Delete(&model.ClassMembership{}).Error; err != nil {
		t.Fatalf("clear existing class member: %v", err)
	}
	membership := model.ClassMembership{ClassID: classID, UserID: userID, Role: model.RoleStudent}
	if err := db.Create(&membership).Error; err != nil {
		t.Fatalf("add class member: %v", err)
	}
}

// MustCreateChallenge creates a challenge and fails the test on error.
func MustCreateChallenge(t *testing.T, db *gorm.DB, ownerID, title, category string) model.Challenge {
	t.Helper()
	challenge := model.Challenge{OwnerID: ownerID, SystemOwned: true}
	if err := db.Create(&challenge).Error; err != nil {
		t.Fatalf("create challenge: %v", err)
	}
	return challenge
}

// MustCreateRevision creates a challenge revision and fails the test on error.
func MustCreateRevision(t *testing.T, db *gorm.DB, challengeID, ownerID, flag, challengeType string) model.ChallengeRevision {
	t.Helper()
	revision := model.ChallengeRevision{
		ChallengeID: challengeID,
		Version:     1,
		Title:       "Test Challenge",
		Description: "Test",
		Category:    "web",
		Type:        challengeType,
		Difficulty:  "easy",
		Status:      model.RevisionPublished,
		Image:       "lure/demo:1.0",
		ExposePort:  80,
	}
	if challengeType == model.ChallengeTypeStaticAttachment || challengeType == model.ChallengeTypeStaticContainer {
		revision.FlagHash = flags.Hash(flag)
	}
	if err := db.Create(&revision).Error; err != nil {
		t.Fatalf("create revision: %v", err)
	}
	guide := model.ChallengeTeachingGuide{
		RevisionID: revision.ID, Principles: "原理", LearningObjectives: "学习目标",
		Environment: "环境", KeyObservations: "关键观察", RecommendedSolution: "推荐解法",
		AlternativeSolutions: "替代解法", CommonPitfalls: "常见误区",
		HintStrategy: "提示策略", GuidanceSteps: "1. 观察现象。\n2. 验证一个变化。", ReferenceSolution: "完整参考解法",
	}
	if err := db.Create(&guide).Error; err != nil {
		t.Fatalf("create teaching guide: %v", err)
	}
	if err := db.Model(&model.Challenge{}).Where("id = ?", challengeID).Update("current_revision_id", revision.ID).Error; err != nil {
		t.Fatalf("update challenge current revision: %v", err)
	}
	return revision
}

// MustCreateTraining creates a training and fails the test on error.
func MustCreateTraining(t *testing.T, db *gorm.DB, ownerID, classID, title string, openAt, deadline *time.Time, status string) model.Training {
	t.Helper()
	training := model.Training{
		ClassID:  classID,
		Title:    title,
		OpenAt:   openAt,
		Deadline: deadline,
		Status:   status,
	}
	if err := db.Create(&training).Error; err != nil {
		t.Fatalf("create training: %v", err)
	}
	return training
}

// MustAddTrainingChallenge adds a training challenge and fails the test on error.
func MustAddTrainingChallenge(t *testing.T, db *gorm.DB, trainingID, revisionID string, _ int, position int) model.TrainingChallenge {
	t.Helper()
	tc := model.TrainingChallenge{
		TrainingID:          trainingID,
		ChallengeRevisionID: revisionID,
		Position:            position,
	}
	if err := db.Create(&tc).Error; err != nil {
		t.Fatalf("add training challenge: %v", err)
	}
	return tc
}
