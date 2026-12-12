package challenge

import (
	"context"
	"errors"
	"net/url"
	"strings"
	"time"

	"gorm.io/gorm"
	"lure.local/server/internal/audit"
	"lure.local/server/internal/deploymentplan"
	"lure.local/server/internal/model"
)

var (
	ErrForbidden    = errors.New("challenge access forbidden")
	ErrNotFound     = errors.New("challenge not found")
	ErrConflict     = errors.New("challenge unavailable")
	ErrTestRequired = errors.New("challenge verification required")
	ErrInvalidInput = errors.New("invalid challenge input")
)

// Service exposes the immutable system catalog plus teacher-owned challenges
// published from AI-generated drafts.
type Service struct {
	db  *gorm.DB
	now func() time.Time
}

func NewService(db *gorm.DB) *Service { return &Service{db: db, now: time.Now} }

type RevisionView struct {
	ID          string    `json:"id"`
	ChallengeID string    `json:"challengeId"`
	Version     int       `json:"version"`
	Title       string    `json:"title"`
	Description string    `json:"description"`
	Category    string    `json:"category"`
	Type        string    `json:"type"`
	Difficulty  string    `json:"difficulty"`
	HasFlag     bool      `json:"hasFlag"`
	AccessURL   string    `json:"accessUrl,omitempty"`
	CreatedAt   time.Time `json:"createdAt"`
	UpdatedAt   time.Time `json:"updatedAt"`
}
type Summary struct {
	ID                string    `json:"id"`
	Code              string    `json:"code,omitempty"`
	Title             string    `json:"title"`
	Category          string    `json:"category"`
	Type              string    `json:"type"`
	Difficulty        string    `json:"difficulty"`
	Version           int       `json:"version"`
	CurrentRevisionID string    `json:"currentRevisionId"`
	UpdatedAt         time.Time `json:"updatedAt"`
	Owned             bool      `json:"owned"`
	Visibility        string    `json:"visibility"`
}
type Detail struct {
	ID                  string         `json:"id"`
	Code                string         `json:"code,omitempty"`
	CurrentRevisionID   *string        `json:"currentRevisionId,omitempty"`
	TrainingChallengeID *string        `json:"trainingChallengeId,omitempty"`
	Revisions           []RevisionView `json:"revisions"`
}

func (service *Service) List(ctx context.Context, actor model.User) ([]Summary, error) {
	if actor.Role != model.RoleTeacher && actor.Role != model.RoleStudent {
		return nil, ErrForbidden
	}
	query := service.db.WithContext(ctx).Model(&model.Challenge{})
	if actor.Role == model.RoleTeacher {
		query = query.Where("system_owned = ? OR owner_id = ?", true, actor.ID)
	} else {
		query = query.Where("visibility = ? OR owner_id = ?", model.ChallengeVisibilityPublic, actor.ID)
	}
	var challenges []model.Challenge
	if err := query.Order("created_at DESC").Find(&challenges).Error; err != nil {
		return nil, err
	}
	ids := make([]string, 0, len(challenges))
	for _, item := range challenges {
		if item.CurrentRevisionID != nil {
			ids = append(ids, *item.CurrentRevisionID)
		}
	}
	if len(ids) == 0 {
		return []Summary{}, nil
	}
	var revisions []model.ChallengeRevision
	if err := service.db.WithContext(ctx).Where("id IN ?", ids).Find(&revisions).Error; err != nil {
		return nil, err
	}
	byID := make(map[string]model.ChallengeRevision, len(revisions))
	for _, revision := range revisions {
		byID[revision.ID] = revision
	}
	configured, err := service.singleFlagConfig(ctx, ids)
	if err != nil {
		return nil, err
	}
	runtimeConfigured, err := service.runtimeAssetConfig(ctx, ids)
	if err != nil {
		return nil, err
	}
	attachments, err := service.attachmentConfig(ctx, ids)
	if err != nil {
		return nil, err
	}
	items := make([]Summary, 0, len(challenges))
	for _, item := range challenges {
		if item.CurrentRevisionID != nil {
			if revision, ok := byID[*item.CurrentRevisionID]; ok && validChallengeDelivery(revision, configured[revision.ID], runtimeConfigured[revision.ID], attachments[revision.ID]) {
				visibility := item.Visibility
				if visibility == "" {
					visibility = model.ChallengeVisibilityPublic
				}
				items = append(items, Summary{ID: item.ID, Code: item.Code, Title: revision.Title, Category: revision.Category, Type: revision.Type, Difficulty: revision.Difficulty, Version: revision.Version, CurrentRevisionID: revision.ID, UpdatedAt: revision.UpdatedAt, Owned: !item.SystemOwned && item.OwnerID == actor.ID, Visibility: visibility})
			}
		}
	}
	return items, nil
}

func (service *Service) Get(ctx context.Context, actor model.User, id string) (Detail, error) {
	if actor.Role != model.RoleStudent && actor.Role != model.RoleTeacher {
		return Detail{}, ErrForbidden
	}
	query := service.db.WithContext(ctx).Model(&model.Challenge{}).Where("id = ?", id)
	if actor.Role == model.RoleTeacher {
		query = query.Where("system_owned = ? OR owner_id = ?", true, actor.ID)
	} else {
		query = query.Where("visibility = ? OR owner_id = ?", model.ChallengeVisibilityPublic, actor.ID)
	}
	var item model.Challenge
	if err := query.First(&item).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return Detail{}, ErrNotFound
		}
		return Detail{}, err
	}
	if item.CurrentRevisionID == nil {
		return Detail{}, ErrNotFound
	}
	var revision model.ChallengeRevision
	if err := service.db.WithContext(ctx).First(&revision, "id = ?", *item.CurrentRevisionID).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return Detail{}, ErrNotFound
		}
		return Detail{}, err
	}
	configured, err := service.singleFlagConfig(ctx, []string{revision.ID})
	if err != nil {
		return Detail{}, err
	}
	runtimeConfigured, err := service.runtimeAssetConfig(ctx, []string{revision.ID})
	if err != nil {
		return Detail{}, err
	}
	attachments, err := service.attachmentConfig(ctx, []string{revision.ID})
	if err != nil {
		return Detail{}, err
	}
	if !validChallengeDelivery(revision, configured[revision.ID], runtimeConfigured[revision.ID], attachments[revision.ID]) {
		return Detail{}, ErrNotFound
	}
	views, err := service.revisionViews(ctx, []model.ChallengeRevision{revision})
	if err != nil {
		return Detail{}, err
	}
	if len(views) != 1 || !views[0].HasFlag {
		return Detail{}, ErrNotFound
	}
	trainingChallengeID, err := service.availableTrainingChallengeID(ctx, actor.ID, revision.ID)
	if err != nil {
		return Detail{}, err
	}
	return Detail{ID: item.ID, Code: item.Code, CurrentRevisionID: item.CurrentRevisionID, TrainingChallengeID: trainingChallengeID, Revisions: views}, nil
}

// Delete removes only a teacher's own generated challenge. Built-in catalog
// entries are immutable. A challenge already used by a training or backed by
// an active container must be detached/closed first so history and provider
// resources cannot be orphaned.
func (service *Service) Delete(ctx context.Context, actor model.User, id string) error {
	if actor.Role != model.RoleTeacher {
		return ErrForbidden
	}
	id = strings.TrimSpace(id)
	if id == "" {
		return ErrNotFound
	}
	return service.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var item model.Challenge
		if err := tx.First(&item, "id = ?", id).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrNotFound
			}
			return err
		}
		if item.SystemOwned || item.OwnerID != actor.ID {
			return ErrForbidden
		}
		var revisionIDs []string
		if err := tx.Model(&model.ChallengeRevision{}).Where("challenge_id = ?", item.ID).Pluck("id", &revisionIDs).Error; err != nil {
			return err
		}
		if len(revisionIDs) > 0 {
			var trainingReferences int64
			if err := tx.Model(&model.TrainingChallenge{}).Where("challenge_revision_id IN ?", revisionIDs).Count(&trainingReferences).Error; err != nil {
				return err
			}
			if trainingReferences > 0 {
				return ErrConflict
			}
			var activeInstances int64
			if err := tx.Model(&model.ArenaInstance{}).
				Where("challenge_revision_id IN ?", revisionIDs).
				Where("status IN ?", []string{model.InstancePending, model.InstanceRunning, model.InstanceDeleting, model.InstanceCleanupFailed}).
				Count(&activeInstances).Error; err != nil {
				return err
			}
			if activeInstances > 0 {
				return ErrConflict
			}
			if err := tx.Where("challenge_revision_id IN ?", revisionIDs).Delete(&model.ArenaInstance{}).Error; err != nil {
				return err
			}
		}
		if err := tx.Where("published_challenge_id = ?", item.ID).Delete(&model.AIQuestionDraft{}).Error; err != nil {
			return err
		}
		if err := tx.Model(&item).Update("current_revision_id", nil).Error; err != nil {
			return err
		}
		if err := tx.Delete(&item).Error; err != nil {
			return err
		}
		return audit.Record(ctx, tx, &actor.ID, "challenge.delete", "challenge", item.ID, "teacher_owned")
	})
}

func (service *Service) availableTrainingChallengeID(ctx context.Context, studentID, revisionID string) (*string, error) {
	if studentID == "" {
		return nil, nil
	}
	now := service.now()
	var ids []string
	err := service.db.WithContext(ctx).Model(&model.TrainingChallenge{}).Select("training_challenges.id").Joins("JOIN trainings ON trainings.id = training_challenges.training_id").Joins("JOIN class_memberships ON class_memberships.class_id = trainings.class_id").Where("training_challenges.challenge_revision_id = ? AND class_memberships.user_id = ?", revisionID, studentID).Where("trainings.status = ?", model.TrainingPublished).Where("trainings.open_at IS NULL OR trainings.open_at <= ?", now).Where("trainings.deadline IS NULL OR trainings.deadline > ?", now).Limit(2).Pluck("training_challenges.id", &ids).Error
	if err != nil {
		return nil, err
	}
	if len(ids) != 1 {
		return nil, nil
	}
	return &ids[0], nil
}

// LatestPublishedRevision resolves only a usable catalog snapshot. Drafts,
// missing/non-HTTPS URLs and malformed multi-Flag revisions cannot be added
// to a training even if a stale current_revision_id points at them.
func LatestPublishedRevision(db *gorm.DB, actor model.User, challengeID string) (model.ChallengeRevision, error) {
	var item model.Challenge
	if err := db.Where("id = ? AND (system_owned = ? OR owner_id = ?)", challengeID, true, actor.ID).First(&item).Error; err != nil || item.CurrentRevisionID == nil {
		return model.ChallengeRevision{}, ErrConflict
	}
	var revision model.ChallengeRevision
	if err := db.First(&revision, "id = ?", *item.CurrentRevisionID).Error; err != nil {
		return model.ChallengeRevision{}, ErrConflict
	}
	var challengeFlags []model.ChallengeFlag
	if err := db.Where("revision_id = ?", revision.ID).Limit(2).Find(&challengeFlags).Error; err != nil {
		return model.ChallengeRevision{}, ErrConflict
	}
	staticFlagReady := len(challengeFlags) == 1 && challengeFlags[0].Final && challengeFlags[0].Position == 1 && challengeFlags[0].AnswerHash != ""
	var runtimeAssets int64
	if err := db.Model(&model.ChallengeRuntimeAsset{}).Where("revision_id = ?", revision.ID).Count(&runtimeAssets).Error; err != nil {
		return model.ChallengeRevision{}, ErrConflict
	}
	var attachments int64
	if err := db.Model(&model.ChallengeAttachment{}).Where("revision_id = ? AND size_bytes > 0 AND sha256 <> '' AND storage_path <> ''", revision.ID).Count(&attachments).Error; err != nil {
		return model.ChallengeRevision{}, ErrConflict
	}
	if !validChallengeDelivery(revision, staticFlagReady, runtimeAssets == 1, attachments == 1) {
		return model.ChallengeRevision{}, ErrConflict
	}
	return revision, nil
}

func (service *Service) revisionViews(ctx context.Context, revisions []model.ChallengeRevision) ([]RevisionView, error) {
	ids := make([]string, 0, len(revisions))
	for _, revision := range revisions {
		ids = append(ids, revision.ID)
	}
	configured, err := service.singleFlagConfig(ctx, ids)
	if err != nil {
		return nil, err
	}
	views := make([]RevisionView, 0, len(revisions))
	for _, revision := range revisions {
		hasFlag := configured[revision.ID] || revision.Type == model.ChallengeTypeDynamicContainer
		views = append(views, RevisionView{ID: revision.ID, ChallengeID: revision.ChallengeID, Version: revision.Version, Title: revision.Title, Description: revision.Description, Category: revision.Category, Type: revision.Type, Difficulty: revision.Difficulty, HasFlag: hasFlag, AccessURL: revision.AccessURL, CreatedAt: revision.CreatedAt, UpdatedAt: revision.UpdatedAt})
	}
	return views, nil
}

func (service *Service) runtimeAssetConfig(ctx context.Context, revisionIDs []string) (map[string]bool, error) {
	result := make(map[string]bool, len(revisionIDs))
	if len(revisionIDs) == 0 {
		return result, nil
	}
	var assets []model.ChallengeRuntimeAsset
	if err := service.db.WithContext(ctx).Select("revision_id").Where("revision_id IN ?", revisionIDs).Find(&assets).Error; err != nil {
		return nil, err
	}
	for _, asset := range assets {
		result[asset.RevisionID] = true
	}
	return result, nil
}

func (service *Service) attachmentConfig(ctx context.Context, revisionIDs []string) (map[string]bool, error) {
	result := make(map[string]bool, len(revisionIDs))
	if len(revisionIDs) == 0 {
		return result, nil
	}
	var attachments []model.ChallengeAttachment
	if err := service.db.WithContext(ctx).Select("revision_id").Where("revision_id IN ? AND size_bytes > 0 AND sha256 <> '' AND storage_path <> ''", revisionIDs).Find(&attachments).Error; err != nil {
		return nil, err
	}
	for _, attachment := range attachments {
		result[attachment.RevisionID] = true
	}
	return result, nil
}

func validChallengeDelivery(revision model.ChallengeRevision, staticFlagReady, runtimeAssetReady, attachmentReady bool) bool {
	if revision.Status != model.RevisionPublished {
		return false
	}
	switch revision.Type {
	case model.ChallengeTypeURL:
		return staticFlagReady && validChallengeURL(revision.AccessURL)
	case model.ChallengeTypeStaticAttachment:
		return staticFlagReady && attachmentReady
	case model.ChallengeTypeDynamicContainer:
		if !supportedRuntimeTemplate(revision.RuntimeTemplate) || strings.TrimSpace(revision.Image) == "" || revision.ExposePort <= 0 {
			return false
		}
		if revision.RuntimeTemplate == deploymentplan.RuntimeCustomImage {
			// Custom images use the same per-instance LURE_FLAG contract as
			// the built-in dynamic runtimes; no fixed ChallengeFlag is needed.
			return true
		}
		if revision.RuntimeTemplate == deploymentplan.RuntimeFileDownload {
			return staticFlagReady && attachmentReady
		}
		return runtimeAssetReady
	default:
		return false
	}
}

func supportedRuntimeTemplate(value string) bool {
	return value == deploymentplan.RuntimeStaticHTML || value == deploymentplan.RuntimeBasicWeb || value == deploymentplan.RuntimeFileDownload || value == deploymentplan.RuntimeCustomImage
}

func (service *Service) singleFlagConfig(ctx context.Context, revisionIDs []string) (map[string]bool, error) {
	result := make(map[string]bool, len(revisionIDs))
	if len(revisionIDs) == 0 {
		return result, nil
	}
	var challengeFlags []model.ChallengeFlag
	if err := service.db.WithContext(ctx).Where("revision_id IN ?", revisionIDs).Order("position ASC").Find(&challengeFlags).Error; err != nil {
		return nil, err
	}
	byRevision := make(map[string][]model.ChallengeFlag, len(revisionIDs))
	for _, flag := range challengeFlags {
		byRevision[flag.RevisionID] = append(byRevision[flag.RevisionID], flag)
	}
	for _, revisionID := range revisionIDs {
		configured := byRevision[revisionID]
		result[revisionID] = len(configured) == 1 && configured[0].Final && configured[0].Position == 1 && configured[0].AnswerHash != ""
	}
	return result, nil
}

func validChallengeURL(raw string) bool {
	parsed, err := url.Parse(raw)
	return err == nil && parsed.Scheme == "https" && parsed.Host != "" && parsed.User == nil
}
