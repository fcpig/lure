package database

import (
	"errors"
	"fmt"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"lure.local/server/internal/auth"
	"lure.local/server/internal/model"
)

// Only for detecting legacy administrator credentials. Never use for seeding.
const legacyDemoPassword = "lure123456"

func fixedTestAccounts() []model.User {
	accounts := make([]model.User, 0, 58)
	for index := 1; index <= 3; index++ {
		username := fmt.Sprintf("teacher%02d", index)
		accounts = append(accounts, model.User{Username: username, Email: username + "@lure.local", Role: model.RoleTeacher})
	}
	for index := 1; index <= 55; index++ {
		username := fmt.Sprintf("student%02d", index)
		accounts = append(accounts, model.User{Username: username, Email: username + "@lure.local", Role: model.RoleStudent})
	}
	return accounts
}

// SeedTestData writes the fixed local acceptance-test identities and a small,
// deterministic class layout. It is intentionally idempotent so local setup and CI can all call the same path.
func (store *Store) SeedTestData(password string) error {
	return seedTestData(store.ORM, password)
}

func seedTestData(db *gorm.DB, password string) error {
	hash, err := auth.HashPassword(password)
	if err != nil {
		return fmt.Errorf("hash test password: %w", err)
	}
	return db.Transaction(func(tx *gorm.DB) error {
		for _, account := range fixedTestAccounts() {
			account.PasswordHash = hash
			result := tx.Clauses(clause.OnConflict{
				Columns:   []clause.Column{{Name: "username"}},
				DoUpdates: clause.AssignmentColumns([]string{"email", "password_hash", "role", "disabled", "updated_at"}),
			}).Create(&account)
			if result.Error != nil {
				return fmt.Errorf("upsert test account %s: %w", account.Username, result.Error)
			}
		}

		nextStudent := 1
		for teacherIndex := 1; teacherIndex <= 3; teacherIndex++ {
			var teacher model.User
			if err := tx.Where("username = ?", fmt.Sprintf("teacher%02d", teacherIndex)).First(&teacher).Error; err != nil {
				return fmt.Errorf("find fixed teacher %d: %w", teacherIndex, err)
			}
			for classIndex := 1; classIndex <= 2; classIndex++ {
				serial := (teacherIndex-1)*2 + classIndex
				class := model.Class{
					Name:        fmt.Sprintf("网络安全实践 %d-%d 班", teacherIndex, classIndex),
					Description: fmt.Sprintf("固定测试班级，由 teacher%02d 负责。", teacherIndex),
					OwnerID:     teacher.ID,
				}
				if err := tx.Where("owner_id = ? AND name = ?", teacher.ID, class.Name).FirstOrCreate(&class).Error; err != nil {
					return fmt.Errorf("create fixed class %d: %w", serial, err)
				}
				training := model.Training{ClassID: class.ID, Title: fmt.Sprintf("第 %d 班基础题单", serial), Description: "固定测试题单，教师可继续从题库编排题目。", Status: model.TrainingPublished}
				if err := tx.Where("class_id = ? AND title = ?", class.ID, training.Title).FirstOrCreate(&training).Error; err != nil {
					return fmt.Errorf("create fixed training %d: %w", serial, err)
				}
				studentCount := 9
				if serial == 6 {
					studentCount = 10
				}
				firstStudent := nextStudent
				nextStudent += studentCount
				for studentIndex := firstStudent; studentIndex < firstStudent+studentCount; studentIndex++ {
					var student model.User
					if err := tx.Where("username = ?", fmt.Sprintf("student%02d", studentIndex)).First(&student).Error; err != nil {
						return fmt.Errorf("find fixed student %d: %w", studentIndex, err)
					}
					membership := model.ClassMembership{ClassID: class.ID, UserID: student.ID, Role: model.RoleStudent}
					if err := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&membership).Error; err != nil {
						return fmt.Errorf("create fixed membership %d/%d: %w", serial, studentIndex, err)
					}
				}
			}
		}
		return nil
	})
}

// SeedDemoAccounts remains as a compatibility alias for existing setup scripts.
func (store *Store) SeedDemoAccounts(password string) error { return store.SeedTestData(password) }

// SeedInitialRecords adds deterministic, varied records used by the local
// packaged installation. It is idempotent and deliberately leaves student01
// without progress so the empty-student experience remains testable.
func (store *Store) SeedInitialRecords() error {
	return store.ORM.Transaction(func(tx *gorm.DB) error {
		links, err := ensureFixedTrainingChallenges(tx)
		if err != nil {
			return err
		}
		if len(links) == 0 {
			return nil
		}

		now := time.Now().UTC()
		for index := 2; index <= 55; index++ {
			username := fmt.Sprintf("student%02d", index)
			var student model.User
			if err := tx.Where("username = ?", username).First(&student).Error; err != nil {
				return fmt.Errorf("find initial student %s: %w", username, err)
			}

			var membership model.ClassMembership
			if err := tx.Where("user_id = ?", student.ID).First(&membership).Error; err != nil {
				return fmt.Errorf("find class for %s: %w", username, err)
			}
			var training model.Training
			if err := tx.Where("class_id = ? AND title LIKE ?", membership.ClassID, "第 % 班基础题单").First(&training).Error; err != nil {
				return fmt.Errorf("find fixed training for %s: %w", username, err)
			}

			// Give every demo student a deterministic pseudo-random trail of one
			// to three solved challenges. This makes fresh installations useful for
			// classroom data views while keeping the seed repeatable and student01
			// as the intentional blank-account walkthrough.
			completed := 1 + (index*7+3)%3
			for linkIndex, link := range links[training.ID] {
				if linkIndex >= completed {
					break
				}
				solvedAt := now.AddDate(0, 0, -(index * 5 % 13)).Add(-time.Duration(3-linkIndex) * time.Hour)
				progress := model.StudentChallengeProgress{
					Base:      model.Base{CreatedAt: solvedAt.Add(-time.Duration(8+index%18) * time.Minute)},
					StudentID: student.ID, TrainingChallengeID: link.ID,
					Status: model.ProgressSolved, SolvedAt: &solvedAt,
				}
				result := tx.Where("student_id = ? AND training_challenge_id = ?", student.ID, link.ID).FirstOrCreate(&progress)
				if err := result.Error; err != nil {
					return fmt.Errorf("seed progress for %s: %w", username, err)
				}
				if result.RowsAffected == 0 {
					continue // Leave previous demo runs and real student attempts untouched.
				}
				if err := tx.Create(&model.Submission{Base: model.Base{CreatedAt: solvedAt}, ProgressID: progress.ID, Result: model.SubmissionCorrect, AnswerHash: "seed-correct-" + progress.ID}).Error; err != nil {
					return err
				}
				for attempt := 0; attempt < 1+(index+linkIndex)%3; attempt++ {
					submission := model.Submission{Base: model.Base{CreatedAt: progress.CreatedAt.Add(time.Duration(attempt+1) * time.Minute)}, ProgressID: progress.ID, Result: model.SubmissionWrong, AnswerHash: fmt.Sprintf("seed-wrong-%02d-%02d-%d", index, linkIndex, attempt)}
					if err := tx.Where("progress_id = ? AND answer_hash = ?", progress.ID, submission.AnswerHash).FirstOrCreate(&submission).Error; err != nil {
						return fmt.Errorf("seed submission for %s: %w", username, err)
					}
				}
			}

		}
		return nil
	})
}

// ensureFixedTrainingChallenges prepares three published built-in challenges in
// each deterministic demo training. Teacher-created trainings are untouched.
func ensureFixedTrainingChallenges(tx *gorm.DB) (map[string][]model.TrainingChallenge, error) {
	var revisions []model.ChallengeRevision
	if err := tx.Joins("JOIN challenges ON challenges.current_revision_id = challenge_revisions.id").Where("challenge_revisions.status = ? AND challenges.system_owned = ?", model.RevisionPublished, true).Order("challenges.code ASC").Find(&revisions).Error; err != nil {
		return nil, fmt.Errorf("find published catalog challenges: %w", err)
	}
	if len(revisions) == 0 {
		return nil, errors.New("no published built-in challenges found; run migrate first")
	}
	if len(revisions) < 3 {
		return nil, errors.New("fewer than three published built-in challenges found; run migrate first")
	}
	var trainings []model.Training
	if err := tx.Where("title LIKE ?", "第 % 班基础题单").Order("created_at ASC").Find(&trainings).Error; err != nil {
		return nil, fmt.Errorf("find fixed trainings: %w", err)
	}
	if len(trainings) == 0 {
		return nil, errors.New("no fixed demo trainings found; run seed-demo first")
	}
	links := make(map[string][]model.TrainingChallenge, len(trainings))
	for _, training := range trainings {
		for position, revision := range revisions[:3] {
			var link model.TrainingChallenge
			err := tx.Where("training_id = ? AND position = ?", training.ID, position+1).First(&link).Error
			if errors.Is(err, gorm.ErrRecordNotFound) {
				link = model.TrainingChallenge{TrainingID: training.ID, ChallengeRevisionID: revision.ID, Position: position + 1}
				switch position {
				case 0:
					link.KnowledgePointIDsJSON = `["web-html","web-javascript"]`
				case 1:
					link.KnowledgePointIDsJSON = `["foundation-crypto"]`
				case 2:
					link.KnowledgePointIDsJSON = `["system-linux-logs"]`
				}
				if err := tx.Create(&link).Error; err != nil {
					return nil, fmt.Errorf("seed training challenge %s: %w", training.Title, err)
				}
			} else if err != nil {
				return nil, fmt.Errorf("find training challenge %s: %w", training.Title, err)
			}
			links[training.ID] = append(links[training.ID], link)
		}
	}
	return links, nil
}
