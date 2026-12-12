package training

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"gorm.io/gorm"
	"lure.local/server/internal/audit"
	"lure.local/server/internal/model"
)

var (
	ErrInvalidInput = errors.New("invalid training input")
	ErrForbidden    = errors.New("training access forbidden")
	ErrNotFound     = errors.New("training not found")
	ErrArchived     = errors.New("class is archived")
)

type Service struct {
	db  *gorm.DB
	now func() time.Time
}

type Input struct {
	Title             string
	Description       string
	LearningObjective string
	OpenAt            *time.Time
	Deadline          *time.Time
	Status            string
}

type Summary struct {
	ID                  string     `json:"id"`
	ClassID             string     `json:"classId"`
	ClassName           string     `json:"className"`
	Title               string     `json:"title"`
	Description         string     `json:"description"`
	LearningObjective   string     `json:"learningObjective"`
	OpenAt              *time.Time `json:"openAt,omitempty"`
	Deadline            *time.Time `json:"deadline,omitempty"`
	Status              string     `json:"status"`
	ChallengeCount      int64      `json:"challengeCount"`
	CompletedChallenges int64      `json:"completedChallenges"`
}

type trainingRow struct {
	model.Training
	ClassName string
}

func NewService(db *gorm.DB) *Service {
	return &Service{db: db, now: time.Now}
}

func (service *Service) List(ctx context.Context, actor model.User, classID string) ([]Summary, error) {
	query := service.db.WithContext(ctx).Model(&model.Training{}).
		Select("trainings.*, classes.name AS class_name").
		Joins("JOIN classes ON classes.id = trainings.class_id")
	if classID != "" {
		query = query.Where("trainings.class_id = ?", classID)
	}
	switch actor.Role {
	case model.RoleTeacher:
		query = query.Where("classes.owner_id = ?", actor.ID)
	case model.RoleStudent:
		query = query.Joins("JOIN class_memberships ON class_memberships.class_id = classes.id").
			Where("class_memberships.user_id = ? AND trainings.status = ? AND classes.archived = ?", actor.ID, model.TrainingPublished, false)
	default:
		return nil, ErrForbidden
	}
	var rows []trainingRow
	if err := query.Order("trainings.created_at DESC").Scan(&rows).Error; err != nil {
		return nil, err
	}
	if len(rows) == 0 {
		return []Summary{}, nil
	}
	ids := make([]string, 0, len(rows))
	for _, row := range rows {
		ids = append(ids, row.ID)
	}
	type countRow struct {
		TrainingID string
		Count      int64
	}
	var challengeRows []countRow
	if err := service.db.WithContext(ctx).Model(&model.TrainingChallenge{}).
		Select("training_id, COUNT(*) AS count").Where("training_id IN ?", ids).
		Group("training_id").Scan(&challengeRows).Error; err != nil {
		return nil, err
	}
	challengeCounts := make(map[string]int64, len(challengeRows))
	for _, row := range challengeRows {
		challengeCounts[row.TrainingID] = row.Count
	}
	completedCounts := make(map[string]int64)
	if actor.Role == model.RoleStudent {
		var completedRows []countRow
		if err := service.db.WithContext(ctx).Model(&model.StudentChallengeProgress{}).
			Select("training_challenges.training_id AS training_id, COUNT(*) AS count").
			Joins("JOIN training_challenges ON training_challenges.id = student_challenge_progresses.training_challenge_id").
			Where("training_challenges.training_id IN ? AND student_challenge_progresses.student_id = ? AND student_challenge_progresses.solved_at IS NOT NULL", ids, actor.ID).
			Group("training_challenges.training_id").Scan(&completedRows).Error; err != nil {
			return nil, err
		}
		for _, row := range completedRows {
			completedCounts[row.TrainingID] = row.Count
		}
	}
	result := make([]Summary, 0, len(rows))
	for _, row := range rows {
		result = append(result, Summary{
			ID: row.ID, ClassID: row.ClassID, ClassName: row.ClassName, Title: row.Title,
			Description: row.Description, LearningObjective: row.LearningObjective, OpenAt: row.OpenAt, Deadline: row.Deadline,
			Status: phase(row.Training, service.now()), ChallengeCount: challengeCounts[row.ID],
			CompletedChallenges: completedCounts[row.ID],
		})
	}
	return result, nil
}

func (service *Service) Get(ctx context.Context, actor model.User, id string) (Summary, error) {
	items, err := service.List(ctx, actor, "")
	if err != nil {
		return Summary{}, err
	}
	for _, item := range items {
		if item.ID == id {
			return item, nil
		}
	}
	return Summary{}, ErrNotFound
}

func (service *Service) Create(ctx context.Context, actor model.User, classID string, input Input) (Summary, error) {
	input, err := validateInput(input)
	if err != nil || actor.Role != model.RoleTeacher {
		return Summary{}, ErrInvalidInput
	}
	class, err := writableOwnedClass(service.db.WithContext(ctx), actor, classID)
	if err != nil {
		return Summary{}, err
	}
	item := model.Training{ClassID: classID, Title: input.Title, Description: input.Description, LearningObjective: input.LearningObjective, OpenAt: input.OpenAt, Deadline: input.Deadline, Status: input.Status}
	if err := service.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Create(&item).Error; err != nil {
			return err
		}
		return audit.Record(ctx, tx, &actor.ID, "training.create", "training", item.ID, "class_id="+classID)
	}); err != nil {
		return Summary{}, err
	}
	return Summary{ID: item.ID, ClassID: classID, ClassName: class.Name, Title: item.Title, Description: item.Description, LearningObjective: item.LearningObjective, OpenAt: item.OpenAt, Deadline: item.Deadline, Status: phase(item, service.now())}, nil
}

func (service *Service) Update(ctx context.Context, actor model.User, id string, input Input) error {
	input, err := validateInput(input)
	if err != nil {
		return err
	}
	return service.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var item model.Training
		if err := tx.First(&item, "id = ?", id).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrNotFound
			}
			return err
		}
		if _, err := writableOwnedClass(tx, actor, item.ClassID); err != nil {
			return err
		}
		updates := map[string]any{"title": input.Title, "description": input.Description, "learning_objective": input.LearningObjective, "open_at": input.OpenAt, "deadline": input.Deadline, "status": input.Status}
		if err := tx.Model(&item).Updates(updates).Error; err != nil {
			return err
		}
		return audit.Record(ctx, tx, &actor.ID, "training.update", "training", item.ID, "status="+input.Status)
	})
}

func validateInput(input Input) (Input, error) {
	input.Title = strings.TrimSpace(input.Title)
	input.Description = strings.TrimSpace(input.Description)
	input.LearningObjective = strings.TrimSpace(input.LearningObjective)
	if len(input.Title) < 2 || len(input.Title) > 160 || len(input.Description) > 2000 || len(input.LearningObjective) > 500 {
		return Input{}, ErrInvalidInput
	}
	if input.Status == "" {
		input.Status = model.TrainingDraft
	}
	if input.Status != model.TrainingDraft && input.Status != model.TrainingPublished && input.Status != model.TrainingArchived {
		return Input{}, ErrInvalidInput
	}
	if input.OpenAt != nil && input.Deadline != nil && !input.Deadline.After(*input.OpenAt) {
		return Input{}, ErrInvalidInput
	}
	return input, nil
}

func decodeKnowledgePointIDs(raw string) []string {
	var values []string
	if json.Unmarshal([]byte(raw), &values) != nil {
		return []string{}
	}
	return values
}

func ownedClass(db *gorm.DB, actor model.User, id string) (model.Class, error) {
	if actor.Role != model.RoleTeacher {
		return model.Class{}, ErrForbidden
	}
	var class model.Class
	if err := db.First(&class, "id = ?", id).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return model.Class{}, ErrNotFound
		}
		return model.Class{}, err
	}
	if class.OwnerID != actor.ID {
		return model.Class{}, ErrForbidden
	}
	return class, nil
}

func writableOwnedClass(db *gorm.DB, actor model.User, id string) (model.Class, error) {
	class, err := ownedClass(db, actor, id)
	if err != nil {
		return model.Class{}, err
	}
	if class.Archived {
		return model.Class{}, ErrArchived
	}
	return class, nil
}

func phase(item model.Training, now time.Time) string {
	if item.Status == model.TrainingArchived {
		return model.TrainingArchived
	}
	if item.Status != model.TrainingPublished {
		return model.TrainingDraft
	}
	if item.OpenAt != nil && item.OpenAt.After(now) {
		return "upcoming"
	}
	if item.Deadline != nil && !item.Deadline.After(now) {
		return "closed"
	}
	return "active"
}
