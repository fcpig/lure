package training

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"gorm.io/gorm"
	"lure.local/server/internal/audit"
	"lure.local/server/internal/challenge"
	"lure.local/server/internal/model"
)

var ErrConflict = errors.New("training challenge conflict")

type ProgressView struct {
	// ID identifies the progress row; students pass it to POST /ai/reviews.
	ID       string  `json:"id,omitempty"`
	Status   string  `json:"status"`
	SolvedAt *string `json:"solvedAt,omitempty"`
}

type StatsView struct {
	SolvedCount    int64 `json:"solvedCount"`
	AttemptedCount int64 `json:"attemptedCount"`
}

type ChallengeItem struct {
	ID                  string        `json:"id"`
	Code                string        `json:"code,omitempty"`
	TrainingID          string        `json:"trainingId"`
	ChallengeRevisionID string        `json:"challengeRevisionId"`
	Position            int           `json:"position"`
	KnowledgePointIDs   []string      `json:"knowledgePointIds"`
	Title               string        `json:"title"`
	Description         string        `json:"description,omitempty"`
	Category            string        `json:"category"`
	Type                string        `json:"type"`
	Difficulty          string        `json:"difficulty"`
	AccessURL           string        `json:"accessUrl,omitempty"`
	MyProgress          *ProgressView `json:"myProgress,omitempty"`
	Stats               *StatsView    `json:"stats,omitempty"`
}

// AddChallenge binds the challenge's latest published revision into the
// training. The revision reference is frozen: later publications do not
// retroactively change existing trainings.
func (service *Service) AddChallenge(ctx context.Context, actor model.User, trainingID, challengeID string, position int) (ChallengeItem, error) {
	if position < 0 {
		return ChallengeItem{}, ErrInvalidInput
	}
	var item model.TrainingChallenge
	var revision model.ChallengeRevision
	if err := service.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		training, err := service.ownedTraining(tx, actor, trainingID)
		if err != nil {
			return err
		}
		revision, err = challenge.LatestPublishedRevision(tx, actor, challengeID)
		if err != nil {
			if errors.Is(err, challenge.ErrConflict) {
				return ErrConflict
			}
			return err
		}
		var duplicated int64
		if err := tx.Model(&model.TrainingChallenge{}).
			Joins("JOIN challenge_revisions ON challenge_revisions.id = training_challenges.challenge_revision_id").
			Where("training_challenges.training_id = ? AND challenge_revisions.challenge_id = ?", training.ID, challengeID).
			Count(&duplicated).Error; err != nil {
			return err
		}
		if duplicated > 0 {
			return ErrConflict
		}
		if position == 0 {
			var maxPosition int
			if err := tx.Model(&model.TrainingChallenge{}).Where("training_id = ?", training.ID).
				Select("COALESCE(MAX(position), 0)").Scan(&maxPosition).Error; err != nil {
				return err
			}
			position = maxPosition + 1
		}
		item = model.TrainingChallenge{
			TrainingID: training.ID, ChallengeRevisionID: revision.ID, Position: position,
		}
		if err := tx.Create(&item).Error; err != nil {
			return err
		}
		return audit.Record(ctx, tx, &actor.ID, "training.challenge_add", "training_challenge", item.ID,
			"revision="+revision.ID)
	}); err != nil {
		return ChallengeItem{}, err
	}
	return ChallengeItem{
		ID: item.ID, TrainingID: item.TrainingID, ChallengeRevisionID: item.ChallengeRevisionID,
		Position: item.Position, Title: revision.Title, Description: revision.Description,
		Category: revision.Category, Type: revision.Type, Difficulty: revision.Difficulty, AccessURL: revision.AccessURL, KnowledgePointIDs: []string{},
	}, nil
}

// UpdateChallenge adjusts position and knowledge points. When the target position is
// occupied the two rows swap places, which is what the editor UI needs.
func (service *Service) UpdateChallenge(ctx context.Context, actor model.User, trainingID, trainingChallengeID string, position *int, knowledgePointInputs ...*[]string) error {
	var knowledgePointIDs *[]string
	if len(knowledgePointInputs) > 0 {
		knowledgePointIDs = knowledgePointInputs[0]
	}
	if position == nil && knowledgePointIDs == nil {
		return ErrInvalidInput
	}
	if position != nil && *position < 1 {
		return ErrInvalidInput
	}
	return service.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		item, err := service.ownedTrainingChallenge(tx, actor, trainingID, trainingChallengeID)
		if err != nil {
			return err
		}
		if position != nil && *position != item.Position {
			originalPosition := item.Position
			var occupant model.TrainingChallenge
			switch err := tx.First(&occupant, "training_id = ? AND position = ?", trainingID, *position).Error; {
			case err == nil:
				// Move occupant aside first so the unique index never collides.
				if err := tx.Model(&occupant).Update("position", -occupant.Position).Error; err != nil {
					return err
				}
				if err := tx.Model(&item).Update("position", *position).Error; err != nil {
					return err
				}
				if err := tx.Model(&occupant).Update("position", originalPosition).Error; err != nil {
					return err
				}
			case errors.Is(err, gorm.ErrRecordNotFound):
				if err := tx.Model(&item).Update("position", *position).Error; err != nil {
					return err
				}
			default:
				return err
			}
		}
		if knowledgePointIDs != nil {
			values := normalizeKnowledgePointIDs(*knowledgePointIDs)
			if len(values) != len(*knowledgePointIDs) {
				return ErrInvalidInput
			}
			var progressCount int64
			if err := tx.Model(&model.StudentChallengeProgress{}).Where("training_challenge_id = ?", item.ID).Count(&progressCount).Error; err != nil {
				return err
			}
			if progressCount > 0 {
				return ErrConflict
			}
			raw, err := json.Marshal(values)
			if err != nil {
				return err
			}
			if err := tx.Model(&item).Update("knowledge_point_ids_json", string(raw)).Error; err != nil {
				return err
			}
		}
		return audit.Record(ctx, tx, &actor.ID, "training.challenge_update", "training_challenge", item.ID, "")
	})
}

// RemoveChallenge refuses to drop a challenge once any student has progress.
func (service *Service) RemoveChallenge(ctx context.Context, actor model.User, trainingID, trainingChallengeID string) error {
	return service.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		item, err := service.ownedTrainingChallenge(tx, actor, trainingID, trainingChallengeID)
		if err != nil {
			return err
		}
		var progressCount int64
		if err := tx.Model(&model.StudentChallengeProgress{}).
			Where("training_challenge_id = ?", item.ID).Count(&progressCount).Error; err != nil {
			return err
		}
		if progressCount > 0 {
			return ErrConflict
		}
		if err := tx.Delete(&item).Error; err != nil {
			return err
		}
		return audit.Record(ctx, tx, &actor.ID, "training.challenge_remove", "training_challenge", item.ID, "")
	})
}

// ListChallenges returns the training's challenge board. Teachers get
// class-wide stats; students get their own progress.
func (service *Service) ListChallenges(ctx context.Context, actor model.User, trainingID string) ([]ChallengeItem, error) {
	db := service.db.WithContext(ctx)
	training, err := service.accessibleTraining(db, actor, trainingID)
	if err != nil {
		return nil, err
	}
	var rows []model.TrainingChallenge
	if err := db.Where("training_id = ?", training.ID).Order("position ASC").Find(&rows).Error; err != nil {
		return nil, err
	}
	items := make([]ChallengeItem, 0, len(rows))
	if len(rows) == 0 {
		return items, nil
	}
	revisionIDs := make([]string, 0, len(rows))
	rowIDs := make([]string, 0, len(rows))
	for _, row := range rows {
		revisionIDs = append(revisionIDs, row.ChallengeRevisionID)
		rowIDs = append(rowIDs, row.ID)
	}
	var revisions []model.ChallengeRevision
	if err := db.Where("id IN ?", revisionIDs).Find(&revisions).Error; err != nil {
		return nil, err
	}
	revisionByID := make(map[string]model.ChallengeRevision, len(revisions))
	challengeIDs := make([]string, 0, len(revisions))
	for _, revision := range revisions {
		revisionByID[revision.ID] = revision
		challengeIDs = append(challengeIDs, revision.ChallengeID)
	}
	var challenges []model.Challenge
	if err := db.Where("id IN ?", challengeIDs).Find(&challenges).Error; err != nil {
		return nil, err
	}
	challengeByID := make(map[string]model.Challenge, len(challenges))
	for _, item := range challenges {
		challengeByID[item.ID] = item
	}
	progressByRow := make(map[string]model.StudentChallengeProgress)
	statsByRow := make(map[string]*StatsView)
	if actor.Role == model.RoleStudent {
		var progresses []model.StudentChallengeProgress
		if err := db.Where("student_id = ? AND training_challenge_id IN ?", actor.ID, rowIDs).
			Find(&progresses).Error; err != nil {
			return nil, err
		}
		for _, progress := range progresses {
			progressByRow[progress.TrainingChallengeID] = progress
		}
	} else {
		type statRow struct {
			TrainingChallengeID string
			Solved              int64
			Attempted           int64
		}
		var statRows []statRow
		if err := db.Model(&model.StudentChallengeProgress{}).
			Select("training_challenge_id, SUM(CASE WHEN solved_at IS NOT NULL THEN 1 ELSE 0 END) AS solved, COUNT(*) AS attempted").
			Where("training_challenge_id IN ?", rowIDs).
			Group("training_challenge_id").Scan(&statRows).Error; err != nil {
			return nil, err
		}
		for _, row := range statRows {
			statsByRow[row.TrainingChallengeID] = &StatsView{SolvedCount: row.Solved, AttemptedCount: row.Attempted}
		}
	}

	for _, row := range rows {
		revision, ok := revisionByID[row.ChallengeRevisionID]
		if !ok {
			continue
		}
		accessURL := revision.AccessURL
		if actor.Role == model.RoleStudent && !IsActive(training, service.now()) {
			accessURL = ""
		}
		item := ChallengeItem{
			ID: row.ID, TrainingID: row.TrainingID, ChallengeRevisionID: row.ChallengeRevisionID,
			Position: row.Position, Title: revision.Title, Description: revision.Description,
			Category: revision.Category, Type: revision.Type, Difficulty: revision.Difficulty,
			Code: challengeByID[revision.ChallengeID].Code, AccessURL: accessURL,
			KnowledgePointIDs: decodeKnowledgePointIDs(row.KnowledgePointIDsJSON),
		}
		if actor.Role == model.RoleStudent {
			progress, ok := progressByRow[row.ID]
			progressView := ProgressView{Status: model.ProgressPending}
			if ok {
				progressView = ProgressView{ID: progress.ID, Status: progress.Status, SolvedAt: formatTime(progress.SolvedAt)}
			}
			item.MyProgress = &progressView
		} else {
			stats := statsByRow[row.ID]
			if stats == nil {
				stats = &StatsView{}
			}
			item.Stats = stats
		}
		items = append(items, item)
	}
	return items, nil
}

func (service *Service) ownedTraining(db *gorm.DB, actor model.User, trainingID string) (model.Training, error) {
	var training model.Training
	if err := db.First(&training, "id = ?", trainingID).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return model.Training{}, ErrNotFound
		}
		return model.Training{}, err
	}
	if _, err := writableOwnedClass(db, actor, training.ClassID); err != nil {
		return model.Training{}, err
	}
	return training, nil
}

func (service *Service) ownedTrainingChallenge(db *gorm.DB, actor model.User, trainingID, trainingChallengeID string) (model.TrainingChallenge, error) {
	if _, err := service.ownedTraining(db, actor, trainingID); err != nil {
		return model.TrainingChallenge{}, err
	}
	var item model.TrainingChallenge
	if err := db.First(&item, "id = ? AND training_id = ?", trainingChallengeID, trainingID).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return model.TrainingChallenge{}, ErrNotFound
		}
		return model.TrainingChallenge{}, err
	}
	return item, nil
}

func (service *Service) accessibleTraining(db *gorm.DB, actor model.User, trainingID string) (model.Training, error) {
	var training model.Training
	if err := db.First(&training, "id = ?", trainingID).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return model.Training{}, ErrNotFound
		}
		return model.Training{}, err
	}
	switch actor.Role {
	case model.RoleTeacher:
		if _, err := ownedClass(db, actor, training.ClassID); err != nil {
			return model.Training{}, err
		}
		return training, nil
	case model.RoleStudent:
		if training.Status != model.TrainingPublished {
			return model.Training{}, ErrNotFound
		}
		var class model.Class
		if err := db.Select("archived").First(&class, "id = ?", training.ClassID).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return model.Training{}, ErrNotFound
			}
			return model.Training{}, err
		}
		if class.Archived {
			return model.Training{}, ErrNotFound
		}
		var membership int64
		if err := db.Model(&model.ClassMembership{}).
			Where("class_id = ? AND user_id = ?", training.ClassID, actor.ID).Count(&membership).Error; err != nil {
			return model.Training{}, err
		}
		if membership == 0 {
			return model.Training{}, ErrNotFound
		}
		return training, nil
	default:
		return model.Training{}, ErrForbidden
	}
}

// IsActive reports whether students may currently start instances and submit
// the final Flag: the training must be published, opened and not past its deadline.
func IsActive(training model.Training, now time.Time) bool {
	return phase(training, now) == "active"
}

func formatTime(value *time.Time) *string {
	if value == nil {
		return nil
	}
	formatted := value.UTC().Format(time.RFC3339)
	return &formatted
}
