package instances

import (
	"errors"

	"gorm.io/gorm"
	"lure.local/server/internal/flags"
	"lure.local/server/internal/model"
)

// resolveTraining loads the training challenge and its bound revision, then
// enforces that the student belongs to the training's class and the training
// is currently active (published, opened, before deadline).
func (service *Service) resolveTraining(tx *gorm.DB, actor model.User, trainingChallengeID string) (model.TrainingChallenge, model.ChallengeRevision, error) {
	var trainingChallenge model.TrainingChallenge
	if err := tx.First(&trainingChallenge, "id = ?", trainingChallengeID).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return model.TrainingChallenge{}, model.ChallengeRevision{}, ErrNotFound
		}
		return model.TrainingChallenge{}, model.ChallengeRevision{}, err
	}
	var training model.Training
	if err := tx.First(&training, "id = ?", trainingChallenge.TrainingID).Error; err != nil {
		return model.TrainingChallenge{}, model.ChallengeRevision{}, err
	}
	if !trainingActive(training, service.now()) {
		return model.TrainingChallenge{}, model.ChallengeRevision{}, ErrConflict
	}
	var class model.Class
	if err := tx.Select("archived").First(&class, "id = ?", training.ClassID).Error; err != nil {
		return model.TrainingChallenge{}, model.ChallengeRevision{}, err
	}
	if class.Archived {
		return model.TrainingChallenge{}, model.ChallengeRevision{}, ErrConflict
	}
	var membership int64
	if err := tx.Model(&model.ClassMembership{}).
		Where("class_id = ? AND user_id = ?", training.ClassID, actor.ID).Count(&membership).Error; err != nil {
		return model.TrainingChallenge{}, model.ChallengeRevision{}, err
	}
	if membership == 0 {
		return model.TrainingChallenge{}, model.ChallengeRevision{}, ErrForbidden
	}
	var revision model.ChallengeRevision
	if err := tx.First(&revision, "id = ?", trainingChallenge.ChallengeRevisionID).Error; err != nil {
		return model.TrainingChallenge{}, model.ChallengeRevision{}, err
	}
	return trainingChallenge, revision, nil
}

// ensureProgress returns the student's progress row, creating it on first
// access. For dynamic_container challenges a fresh per-instance flag is
// generated and its hash stored; the plaintext is returned for container
// injection and never persisted. Rotating on each launch is safe because a
// progress has at most one active instance and the previous container is torn
// down before a new one starts.
func (service *Service) ensureProgress(tx *gorm.DB, studentID string, trainingChallenge model.TrainingChallenge, revision model.ChallengeRevision) (model.StudentChallengeProgress, string, error) {
	dynamic := revision.Type == model.ChallengeTypeDynamicContainer
	flag := ""
	if dynamic {
		generated, genErr := flags.Generate()
		if genErr != nil {
			return model.StudentChallengeProgress{}, "", genErr
		}
		flag = generated
	}

	var progress model.StudentChallengeProgress
	err := tx.First(&progress, "student_id = ? AND training_challenge_id = ?", studentID, trainingChallenge.ID).Error
	switch {
	case err == nil:
		if dynamic {
			if err := tx.Model(&progress).Update("dynamic_flag_hash", flags.Hash(flag)).Error; err != nil {
				return model.StudentChallengeProgress{}, "", err
			}
		}
		return progress, flag, nil
	case errors.Is(err, gorm.ErrRecordNotFound):
		progress = model.StudentChallengeProgress{
			StudentID: studentID, TrainingChallengeID: trainingChallenge.ID, Status: model.ProgressPending,
		}
		if dynamic {
			progress.DynamicFlagHash = flags.Hash(flag)
		}
		if err := tx.Create(&progress).Error; err != nil {
			return model.StudentChallengeProgress{}, "", err
		}
		return progress, flag, nil
	default:
		return model.StudentChallengeProgress{}, "", err
	}
}
