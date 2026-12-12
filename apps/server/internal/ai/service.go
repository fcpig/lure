// Package ai implements the platform AI teaching aids: post-solve reviews,
// class analyses, guided chat, and teacher-authored single-file exercises.
// It never judges flags, changes completion states or touches permissions, and every
// model call happens outside database transactions so an AI outage cannot
// block core training flows.
package ai

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"gorm.io/gorm"
	"lure.local/server/internal/audit"
	"lure.local/server/internal/model"
)

var (
	ErrDisabled             = errors.New("ai features disabled")
	ErrForbidden            = errors.New("ai report access forbidden")
	ErrNotFound             = errors.New("ai report subject not found")
	ErrInvalidInput         = errors.New("ai report input invalid")
	ErrRateLimited          = errors.New("ai report regeneration rate limited")
	ErrDailyLimit           = errors.New("daily ai generation limit reached")
	ErrInsufficientEvidence = errors.New("insufficient evidence for ai analysis")
	// ErrConfiguration distinguishes an invalid AI environment from a normal
	// application failure. Callers can return a useful 503 without exposing
	// the configured API key or the provider's internal details.
	ErrConfiguration = errors.New("ai configuration invalid")
)

// regenerateWindow throttles force-regeneration per subject so a student or
// teacher cannot burn tokens by re-requesting in a loop.
const regenerateWindow = 10 * time.Minute

const (
	modelRequestTimeout       = 80 * time.Second
	maxConcurrentGenerations  = 20
	maxConcurrentChatsPerUser = 2
)

// Settings carries the effective AI configuration. The API key must never be
// logged or echoed back through any response built from this struct.
type Settings struct {
	Enabled    bool
	APIBaseURL string
	APIKey     string
	Model      string
	// EmbeddingModel names the embeddings model used by the system RAG
	// pipeline. An empty value disables vector retrieval and keeps the
	// keyword fallback.
	EmbeddingModel string
}

// Timeout returns the platform's single, fixed AI request limit.
func (settings Settings) Timeout() time.Duration {
	return modelRequestTimeout
}

// SettingsFunc adapts the platform settings service without importing it.
type SettingsFunc func(ctx context.Context) (Settings, error)

type Service struct {
	db                     *gorm.DB
	settings               SettingsFunc
	clientFactory          ClientFactory
	now                    func() time.Time
	userGenerationMu       sync.Mutex
	userGenerationAttempts map[string][]time.Time
	generalConvMu          sync.Mutex
	generalConvLocks       map[string]*sync.Mutex
	chatSlotsMu            sync.Mutex
	chatSlots              map[string]chan struct{}
	generationSlots        chan struct{}
	workWake               chan struct{}
	// knowledgeMu guards the in-memory snapshot of embedded system knowledge
	// chunks; it is refreshed by the background vector warmup only.
	knowledgeMu      sync.RWMutex
	knowledgeEntries []knowledgeVectorEntry
	knowledgeModel   string
	knowledgeDims    int
	knowledgeLoaded  bool
	keywordMu        sync.RWMutex
	keywordEntries   []keywordKnowledgeEntry
	keywordLoadedAt  time.Time
}

func NewService(db *gorm.DB, settings SettingsFunc, factories ...ClientFactory) *Service {
	factory := APIClientFactory
	if len(factories) > 0 && factories[0] != nil {
		factory = factories[0]
	}
	return &Service{
		db: db, settings: settings, clientFactory: factory, now: time.Now,
		userGenerationAttempts: make(map[string][]time.Time),
		generalConvLocks:       make(map[string]*sync.Mutex),
		chatSlots:              make(map[string]chan struct{}),
		generationSlots:        make(chan struct{}, maxConcurrentGenerations),
		workWake:               make(chan struct{}, 1),
	}
}

func (service *Service) wakeWorker() {
	select {
	case service.workWake <- struct{}{}:
	default:
	}
}

func (service *Service) workerWakeups() <-chan struct{} { return service.workWake }

// WakeProfileMaintenance asks the worker to refresh eligible compact learning
// profiles without making the request path wait for a model response.
func (service *Service) WakeProfileMaintenance() { service.wakeWorker() }

// withGenerationSlot limits every outbound model request together. Waiting
// observes ctx, so a saturated provider cannot consume HTTP workers forever.
func (service *Service) withGenerationSlot(ctx context.Context, run func() error) error {
	select {
	case service.generationSlots <- struct{}{}:
		defer func() { <-service.generationSlots }()
		return run()
	case <-ctx.Done():
		return ctx.Err()
	}
}

// RequestReview accepts a training-review request for the student's own
// solved progress. Existing reports are reused unless force is set.
func (service *Service) RequestReview(ctx context.Context, actor model.User, progressID string, force bool) (model.AIReport, error) {
	if err := service.ensureEnabled(ctx); err != nil {
		return model.AIReport{}, err
	}
	if actor.Role != model.RoleStudent {
		return model.AIReport{}, ErrForbidden
	}
	progress, err := service.loadProgress(ctx, progressID)
	if err != nil {
		return model.AIReport{}, err
	}
	if progress.StudentID != actor.ID {
		return model.AIReport{}, ErrForbidden
	}
	if progress.Status != model.ProgressSolved {
		return model.AIReport{}, ErrInvalidInput
	}
	if !service.allowUserGeneration(actor.ID, service.now()) {
		return model.AIReport{}, ErrRateLimited
	}
	return service.ensureReport(ctx, actor, model.AIReportKindTrainingReview, progress.ID, force, "ai.review_request")
}

// RequestClassAnalysis accepts a class-analysis request for a training in a
// class the teacher owns. Admins observe through GetReport/ListReports only.
func (service *Service) RequestClassAnalysis(ctx context.Context, actor model.User, classID, trainingID string, force bool) (model.AIReport, error) {
	if err := service.ensureEnabled(ctx); err != nil {
		return model.AIReport{}, err
	}
	if actor.Role != model.RoleTeacher {
		return model.AIReport{}, ErrForbidden
	}
	var class model.Class
	if err := service.db.WithContext(ctx).First(&class, "id = ?", classID).Error; err != nil {
		return model.AIReport{}, notFoundOr(err)
	}
	if class.OwnerID != actor.ID {
		return model.AIReport{}, ErrForbidden
	}
	var training model.Training
	if err := service.db.WithContext(ctx).First(&training, "id = ?", trainingID).Error; err != nil {
		return model.AIReport{}, notFoundOr(err)
	}
	if training.ClassID != class.ID {
		return model.AIReport{}, ErrNotFound
	}
	if err := service.requireClassAnalysisEvidence(ctx, class.ID, training.ID); err != nil {
		return model.AIReport{}, err
	}
	if !service.allowUserGeneration(actor.ID, service.now()) {
		return model.AIReport{}, ErrRateLimited
	}
	return service.ensureReport(ctx, actor, model.AIReportKindClassAnalysis, training.ID, force, "ai.class_analysis_request")
}

func (service *Service) requireClassAnalysisEvidence(ctx context.Context, classID, trainingID string) error {
	db := service.db.WithContext(ctx)
	var memberCount, challengeCount, attemptCount int64
	if err := db.Model(&model.ClassMembership{}).Where("class_id = ?", classID).Count(&memberCount).Error; err != nil {
		return err
	}
	if err := db.Model(&model.TrainingChallenge{}).Where("training_id = ?", trainingID).Count(&challengeCount).Error; err != nil {
		return err
	}
	if memberCount == 0 || challengeCount == 0 {
		return ErrInsufficientEvidence
	}
	if err := db.Table("student_challenge_progresses AS progress").
		Joins("JOIN training_challenges AS links ON links.id = progress.training_challenge_id").
		Joins("JOIN class_memberships AS memberships ON memberships.user_id = progress.student_id AND memberships.class_id = ?", classID).
		Where("links.training_id = ?", trainingID).Count(&attemptCount).Error; err != nil {
		return err
	}
	if attemptCount == 0 {
		return ErrInsufficientEvidence
	}
	return nil
}

// GetReport returns one report after re-checking that the actor may read it.
func (service *Service) GetReport(ctx context.Context, actor model.User, reportID string) (model.AIReport, error) {
	var report model.AIReport
	if err := service.db.WithContext(ctx).First(&report, "id = ?", reportID).Error; err != nil {
		return model.AIReport{}, notFoundOr(err)
	}
	if err := service.authorizeSubject(ctx, actor, report.Kind, report.SubjectID); err != nil {
		return model.AIReport{}, err
	}
	return report, nil
}

// ListReports returns the newest reports for a subject the actor may read.
func (service *Service) ListReports(ctx context.Context, actor model.User, kind, subjectID string) ([]model.AIReport, error) {
	if kind != model.AIReportKindTrainingReview && kind != model.AIReportKindClassAnalysis && kind != model.AIReportKindLearningPlan {
		return nil, ErrInvalidInput
	}
	if err := service.authorizeSubject(ctx, actor, kind, subjectID); err != nil {
		return nil, err
	}
	reports := []model.AIReport{}
	err := service.db.WithContext(ctx).
		Where("kind = ? AND subject_id = ?", kind, subjectID).
		Order("created_at DESC").Limit(20).Find(&reports).Error
	return reports, err
}

func (service *Service) ensureEnabled(ctx context.Context) error {
	settings, err := service.settings(ctx)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrConfiguration, err)
	}
	if !settings.Enabled {
		return ErrDisabled
	}
	return nil
}

// ensureReport reuses the newest report for the subject when possible and
// otherwise creates a fresh pending row inside a short transaction. The
// actual model call happens later in the worker, never here.
func (service *Service) ensureReport(ctx context.Context, actor model.User, kind, subjectID string, force bool, auditAction string) (model.AIReport, error) {
	var report model.AIReport
	err := service.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var latest model.AIReport
		err := tx.Where("kind = ? AND subject_id = ?", kind, subjectID).
			Order("created_at DESC").First(&latest).Error
		switch {
		case err == nil:
			if latest.Status == model.AIReportPending || latest.Status == model.AIReportRunning {
				report = latest
				return nil
			}
			if !force {
				report = latest
				return nil
			}
			if service.now().Sub(latest.CreatedAt) < regenerateWindow {
				return ErrRateLimited
			}
		case errors.Is(err, gorm.ErrRecordNotFound):
		default:
			return err
		}
		report = model.AIReport{Kind: kind, SubjectID: subjectID, Status: model.AIReportPending}
		if err := tx.Create(&report).Error; err != nil {
			return err
		}
		return audit.Record(ctx, tx, &actor.ID, auditAction, "ai_report", report.ID, "")
	})
	if err != nil {
		return model.AIReport{}, err
	}
	if report.Status == model.AIReportPending {
		service.wakeWorker()
	}
	return report, nil
}

// authorizeSubject enforces the read boundary per report kind: a training
// review belongs to the student who owns the progress; a class analysis is
// visible to the owning teacher.
func (service *Service) authorizeSubject(ctx context.Context, actor model.User, kind, subjectID string) error {
	switch kind {
	case model.AIReportKindTrainingReview:
		progress, err := service.loadProgress(ctx, subjectID)
		if err != nil {
			return err
		}
		if actor.Role != model.RoleStudent || progress.StudentID != actor.ID {
			return ErrForbidden
		}
		return nil
	case model.AIReportKindClassAnalysis:
		if actor.Role != model.RoleTeacher {
			return ErrForbidden
		}
		var training model.Training
		if err := service.db.WithContext(ctx).First(&training, "id = ?", subjectID).Error; err != nil {
			return notFoundOr(err)
		}
		var class model.Class
		if err := service.db.WithContext(ctx).First(&class, "id = ?", training.ClassID).Error; err != nil {
			return notFoundOr(err)
		}
		if class.OwnerID != actor.ID {
			return ErrForbidden
		}
		return nil
	case model.AIReportKindLearningPlan:
		if actor.Role != model.RoleStudent || subjectID != actor.ID {
			return ErrForbidden
		}
		return nil
	default:
		return ErrInvalidInput
	}
}

func (service *Service) loadProgress(ctx context.Context, progressID string) (model.StudentChallengeProgress, error) {
	var progress model.StudentChallengeProgress
	if err := service.db.WithContext(ctx).First(&progress, "id = ?", progressID).Error; err != nil {
		return model.StudentChallengeProgress{}, notFoundOr(err)
	}
	return progress, nil
}

func notFoundOr(err error) error {
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return ErrNotFound
	}
	return err
}
