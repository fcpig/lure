package submission

import (
	"context"
	"errors"
	"log/slog"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"lure.local/server/internal/audit"
	"lure.local/server/internal/flags"
	"lure.local/server/internal/model"
)

var (
	ErrForbidden     = errors.New("submission forbidden")
	ErrNotFound      = errors.New("submission target not found")
	ErrConflict      = errors.New("submission conflict")
	ErrInvalidInput  = errors.New("submission input invalid")
	ErrMisconfigured = errors.New("challenge must have exactly one final flag")
)

const (
	rateWindow             = time.Minute
	rateLimit              = 5
	practiceAttemptSoftCap = 1024
	practiceAttemptHardCap = 4096
)

type Service struct {
	db                *gorm.DB
	now               func() time.Time
	practiceMu        sync.Mutex
	practiceAttempts  map[string][]time.Time
	instanceDestroyer InstanceDestroyer
	profileWake       func()
}

// InstanceDestroyer persists cleanup jobs and wakes the background reconciler.
// These methods must not wait for the container provider to delete resources.
type InstanceDestroyer interface {
	DestroyForProgress(context.Context, string) error
	DestroyForInstance(context.Context, string) error
}

func NewService(db *gorm.DB) *Service {
	return &Service{db: db, now: time.Now, practiceAttempts: make(map[string][]time.Time)}
}

func (service *Service) SetInstanceDestroyer(destroyer InstanceDestroyer) {
	service.instanceDestroyer = destroyer
}

// SetProfileWake attaches the asynchronous profile worker without coupling
// submission validation to the AI package or a model request.
func (service *Service) SetProfileWake(wake func()) { service.profileWake = wake }

func (service *Service) wakeProfile() {
	if service.profileWake != nil {
		service.profileWake()
	}
}

type Result struct {
	ID              string `json:"id"`
	Result          string `json:"result"`
	ChallengeSolved bool   `json:"challengeSolved"`
	// ProfileUpdateQueued reports that this student submission created new
	// learning evidence for the low-frequency profile worker to consume.
	ProfileUpdateQueued bool      `json:"profileUpdateQueued"`
	SubmittedAt         time.Time `json:"submittedAt"`
}

// Submit judges a flag against a student's progress. Rate limiting, duplicate
// detection, comparison and first-solve state transition all run inside one transaction
// so a correct submission is recorded exactly once under concurrency. Every
// training submission is persisted with a one-way hash of its submitted Flag.
func (service *Service) Submit(ctx context.Context, actor model.User, trainingChallengeID, flag string) (Result, error) {
	if actor.Role != model.RoleStudent {
		return Result{}, ErrForbidden
	}
	flag = strings.TrimSpace(flag)
	if trainingChallengeID == "" || !flags.ValidFormat(flag) {
		return Result{}, ErrInvalidInput
	}
	var result Result
	var solvedProgressID string
	err := service.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		trainingChallenge, revision, err := service.resolve(tx, actor, trainingChallengeID)
		if err != nil {
			return err
		}

		progress, err := service.progressFor(tx, actor.ID, trainingChallenge.ID)
		if err != nil {
			return err
		}

		// Keep the comparison in the same location as GORM's automatic
		// CreatedAt timestamps. SQLite compares datetime values as text, so
		// mixing local timestamps with UTC offsets can extend a one-minute
		// window by the local timezone offset.
		now := service.now()

		target, hasTarget, err := service.resolveFlag(tx, revision.ID)
		if err != nil {
			return err
		}
		answerHash := flags.Hash(flag)
		var flagID *string
		if hasTarget {
			flagID = &target.ID
		}
		if progress.Status == model.ProgressSolved {
			allowed, err := service.allowTraining(tx, progress.ID, now)
			if err != nil {
				return err
			}
			if !allowed {
				return service.record(ctx, tx, progress.ID, flagID, model.SubmissionRateLimited, answerHash, true, &result)
			}
			return service.record(ctx, tx, progress.ID, flagID, model.SubmissionDuplicate, answerHash, true, &result)
		}

		if hasTarget {
			if !flags.Matches(flag, target.AnswerHash) {
				allowed, err := service.allowTraining(tx, progress.ID, now)
				if err != nil {
					return err
				}
				if !allowed {
					return service.record(ctx, tx, progress.ID, flagID, model.SubmissionRateLimited, answerHash, false, &result)
				}
				return service.record(ctx, tx, progress.ID, flagID, model.SubmissionWrong, answerHash, false, &result)
			}
		} else if !service.correct(revision, progress, flag) {
			allowed, err := service.allowTraining(tx, progress.ID, now)
			if err != nil {
				return err
			}
			if !allowed {
				return service.record(ctx, tx, progress.ID, nil, model.SubmissionRateLimited, answerHash, false, &result)
			}
			return service.record(ctx, tx, progress.ID, nil, model.SubmissionWrong, answerHash, false, &result)
		}

		solvedAt := now
		// Guard on the current status so two concurrent correct submissions
		// cannot both complete: only the transaction that flips pending→solved
		// wins; the loser sees 0 rows and records a duplicate instead.
		update := tx.Model(&model.StudentChallengeProgress{}).
			Where("id = ? AND status = ?", progress.ID, model.ProgressPending).
			Updates(map[string]any{"status": model.ProgressSolved, "solved_at": solvedAt})
		if update.Error != nil {
			return update.Error
		}
		if update.RowsAffected == 0 {
			return service.record(ctx, tx, progress.ID, flagID, model.SubmissionDuplicate, answerHash, true, &result)
		}
		solvedProgressID = progress.ID
		if err := service.record(ctx, tx, progress.ID, flagID, model.SubmissionCorrect, answerHash, true, &result); err != nil {
			return err
		}
		result.ProfileUpdateQueued = true
		return audit.Record(ctx, tx, &actor.ID, "submission.correct", "student_challenge_progress", progress.ID, "")
	})
	if err != nil {
		return Result{}, err
	}
	if result.ProfileUpdateQueued {
		service.wakeProfile()
	}
	if solvedProgressID != "" && service.instanceDestroyer != nil {
		if err := service.instanceDestroyer.DestroyForProgress(context.WithoutCancel(ctx), solvedProgressID); err != nil {
			slog.Warn("destroy solved arena instance", "progressId", solvedProgressID, "error", err)
		}
	}
	return result, nil
}

// allowTraining uses persisted submissions so all processes share one sliding
// window. Rate-limited retries are intentionally excluded: they must not keep
// extending a student's lockout.
func (service *Service) allowTraining(tx *gorm.DB, progressID string, now time.Time) (bool, error) {
	var count int64
	cutoff := now.Add(-rateWindow)
	if err := tx.Model(&model.Submission{}).
		Where("progress_id = ? AND result IN ? AND created_at > ?", progressID, []string{model.SubmissionWrong, model.SubmissionDuplicate}, cutoff).
		Count(&count).Error; err != nil {
		return false, err
	}
	return count < rateLimit, nil
}

func (service *Service) resolveFlag(tx *gorm.DB, revisionID string) (model.ChallengeFlag, bool, error) {
	var targets []model.ChallengeFlag
	if err := tx.Where("revision_id = ?", revisionID).Order("position ASC").Limit(2).Find(&targets).Error; err != nil {
		return model.ChallengeFlag{}, false, err
	}
	if len(targets) == 0 {
		// Compatibility for historical dynamic revisions whose per-student
		// final Flag is stored on progress rather than challenge_flags.
		return model.ChallengeFlag{}, false, nil
	}
	if len(targets) != 1 || !targets[0].Final || targets[0].Position != 1 || targets[0].AnswerHash == "" {
		return model.ChallengeFlag{}, false, ErrMisconfigured
	}
	return targets[0], true, nil
}

// Practice judges a standalone revision. Correct student work becomes a
// separate learning-evidence record, never a class progress or
// submission; teacher testing stays completely unrecorded.
func (service *Service) Practice(ctx context.Context, actor model.User, revisionID, flag string) (Result, error) {
	if actor.Role != model.RoleStudent && actor.Role != model.RoleTeacher {
		return Result{}, ErrForbidden
	}
	flag = strings.TrimSpace(flag)
	if revisionID == "" || !flags.ValidFormat(flag) {
		return Result{}, ErrInvalidInput
	}
	now := service.now().UTC()
	var revision model.ChallengeRevision
	query := service.db.WithContext(ctx).Table("challenge_revisions AS revisions").
		Select("revisions.*").
		Joins("JOIN challenges ON challenges.id = revisions.challenge_id").
		Where("revisions.id = ? AND revisions.status = ? AND challenges.current_revision_id = revisions.id", revisionID, model.RevisionPublished)
	if actor.Role == model.RoleTeacher {
		query = query.Where("challenges.system_owned = ? OR challenges.owner_id = ?", true, actor.ID)
	} else {
		query = query.Where("challenges.visibility = ? OR challenges.owner_id = ?", model.ChallengeVisibilityPublic, actor.ID)
	}
	err := query.First(&revision).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return Result{}, ErrNotFound
	}
	if err != nil {
		return Result{}, err
	}
	if !service.allowPractice(actor.ID+":"+revisionID, now) {
		return Result{ID: uuid.NewString(), Result: model.SubmissionRateLimited, ChallengeSolved: false, SubmittedAt: now}, nil
	}
	target, hasTarget, err := service.resolveFlag(service.db.WithContext(ctx), revision.ID)
	if err != nil {
		return Result{}, err
	}
	correct := hasTarget && flags.Matches(flag, target.AnswerHash)
	if !hasTarget {
		correct = service.correct(revision, model.StudentChallengeProgress{}, flag)
	}
	outcome := model.SubmissionWrong
	profileUpdateQueued := false
	if correct {
		outcome = model.SubmissionCorrect
		if actor.Role == model.RoleStudent {
			if err := service.recordPracticeEvidence(ctx, actor.ID, revision.ID, practiceSource(service.db.WithContext(ctx), revision.ChallengeID)); err != nil {
				slog.Warn("record standalone practice evidence", "revisionId", revision.ID, "error", err)
			} else {
				profileUpdateQueued = true
			}
		}
	}
	result := Result{ID: uuid.NewString(), Result: outcome, ChallengeSolved: correct, ProfileUpdateQueued: profileUpdateQueued, SubmittedAt: now}
	if result.ProfileUpdateQueued {
		service.wakeProfile()
	}
	return result, nil
}

// PracticeInstance judges the ephemeral Flag of a standalone dynamic attempt.
// A correct student attempt is recorded as isolated learning evidence and the
// instance is then closed; it never becomes class progress.
func (service *Service) PracticeInstance(ctx context.Context, actor model.User, instanceID, flag string) (Result, error) {
	if actor.Role != model.RoleStudent && actor.Role != model.RoleTeacher {
		return Result{}, ErrForbidden
	}
	instanceID, flag = strings.TrimSpace(instanceID), strings.TrimSpace(flag)
	if instanceID == "" || !flags.ValidFormat(flag) {
		return Result{}, ErrInvalidInput
	}
	now := service.now().UTC()
	var instance model.ArenaInstance
	err := service.db.WithContext(ctx).Table("arena_instances AS instances").
		Select("instances.*").
		Joins("JOIN challenge_revisions AS revisions ON revisions.id = instances.challenge_revision_id").
		Joins("JOIN challenges ON challenges.id = revisions.challenge_id").
		Where("instances.id = ? AND instances.owner_id = ? AND instances.progress_id IS NULL", instanceID, actor.ID).
		Where("instances.status = ? AND instances.dynamic_flag_hash <> ''", model.InstanceRunning).
		Where("revisions.type = ? AND revisions.status = ? AND challenges.current_revision_id = revisions.id", model.ChallengeTypeDynamicContainer, model.RevisionPublished).
		Where("challenges.visibility = ? OR challenges.owner_id = ?", model.ChallengeVisibilityPublic, actor.ID).
		First(&instance).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return Result{}, ErrNotFound
	}
	if err != nil {
		return Result{}, err
	}
	if !service.allowPractice(actor.ID+":instance:"+instanceID, now) {
		return Result{ID: uuid.NewString(), Result: model.SubmissionRateLimited, ChallengeSolved: false, SubmittedAt: now}, nil
	}
	target, hasTarget, err := service.resolveFlag(service.db.WithContext(ctx), instance.ChallengeRevisionID)
	if err != nil {
		return Result{}, err
	}
	correct := flags.Matches(flag, instance.DynamicFlagHash)
	if hasTarget {
		correct = flags.Matches(flag, target.AnswerHash)
	}
	outcome := model.SubmissionWrong
	profileUpdateQueued := false
	if correct {
		outcome = model.SubmissionCorrect
		if actor.Role == model.RoleStudent {
			if err := service.recordPracticeEvidence(ctx, actor.ID, instance.ChallengeRevisionID, practiceSource(service.db.WithContext(ctx), instance.ChallengeRevisionID)); err != nil {
				slog.Warn("record standalone arena evidence", "revisionId", instance.ChallengeRevisionID, "error", err)
			} else {
				profileUpdateQueued = true
			}
		}
		if service.instanceDestroyer != nil {
			if err := service.instanceDestroyer.DestroyForInstance(context.WithoutCancel(ctx), instance.ID); err != nil {
				slog.Warn("destroy solved standalone arena instance", "instanceId", instance.ID, "error", err)
			}
		}
	}
	result := Result{ID: uuid.NewString(), Result: outcome, ChallengeSolved: correct, ProfileUpdateQueued: profileUpdateQueued, SubmittedAt: now}
	if result.ProfileUpdateQueued {
		service.wakeProfile()
	}
	return result, nil
}

func (service *Service) recordPracticeEvidence(ctx context.Context, studentID, revisionID, source string) error {
	evidence := model.StudentPracticeEvidence{StudentID: studentID, ChallengeRevisionID: revisionID, Source: source, SolvedAt: service.now().UTC()}
	return service.db.WithContext(ctx).Clauses(clause.OnConflict{DoNothing: true}).Create(&evidence).Error
}

func practiceSource(db *gorm.DB, challengeOrRevisionID string) string {
	var challenge model.Challenge
	query := db
	if err := query.First(&challenge, "id = ?", challengeOrRevisionID).Error; err != nil {
		query = db.Table("challenge_revisions AS revisions").Select("challenges.*").Joins("JOIN challenges ON challenges.id = revisions.challenge_id")
		_ = query.First(&challenge, "revisions.id = ?", challengeOrRevisionID).Error
	}
	if challenge.Visibility == model.ChallengeVisibilityPersonal {
		return "personal_ai"
	}
	return "free_practice"
}

func (service *Service) allowPractice(key string, now time.Time) bool {
	service.practiceMu.Lock()
	defer service.practiceMu.Unlock()
	if service.practiceAttempts == nil {
		service.practiceAttempts = make(map[string][]time.Time)
	}
	service.evictPracticeAttemptsLocked(now)
	cutoff := now.Add(-rateWindow)
	recent := service.practiceAttempts[key][:0]
	for _, attempt := range service.practiceAttempts[key] {
		if attempt.After(cutoff) {
			recent = append(recent, attempt)
		}
	}
	if len(recent) >= rateLimit {
		service.practiceAttempts[key] = recent
		return false
	}
	service.practiceAttempts[key] = append(recent, now)
	service.evictPracticeAttemptsLocked(now)
	return true
}

// evictPracticeAttemptsLocked keeps the process-local limiter bounded even
// when callers send many syntactically valid but unknown resource IDs. It is
// deliberately best-effort: the database authorization above remains the
// source of truth for which practice target is valid.
func (service *Service) evictPracticeAttemptsLocked(now time.Time) {
	cutoff := now.Add(-rateWindow)
	for key, attempts := range service.practiceAttempts {
		if len(attempts) == 0 || !attempts[len(attempts)-1].After(cutoff) {
			delete(service.practiceAttempts, key)
		}
	}
	if len(service.practiceAttempts) <= practiceAttemptHardCap {
		return
	}
	type entry struct {
		key      string
		lastSeen time.Time
	}
	entries := make([]entry, 0, len(service.practiceAttempts))
	for key, attempts := range service.practiceAttempts {
		entries = append(entries, entry{key: key, lastSeen: attempts[len(attempts)-1]})
	}
	sort.Slice(entries, func(left, right int) bool {
		return entries[left].lastSeen.Before(entries[right].lastSeen)
	})
	for _, item := range entries[:len(entries)-practiceAttemptSoftCap] {
		delete(service.practiceAttempts, item.key)
	}
}

func (service *Service) correct(revision model.ChallengeRevision, progress model.StudentChallengeProgress, flag string) bool {
	if revision.Type == model.ChallengeTypeDynamicContainer {
		return flags.Matches(flag, progress.DynamicFlagHash)
	}
	return flags.Matches(flag, revision.FlagHash)
}

func (service *Service) record(ctx context.Context, tx *gorm.DB, progressID string, flagID *string, outcome, answerHash string, challengeSolved bool, out *Result) error {
	submission := model.Submission{ProgressID: progressID, FlagID: flagID, Result: outcome, AnswerHash: answerHash}
	if err := tx.Create(&submission).Error; err != nil {
		return err
	}
	var progress model.StudentChallengeProgress
	if err := tx.First(&progress, "id = ?", progressID).Error; err != nil {
		return err
	}
	*out = Result{ID: submission.ID, Result: outcome, ChallengeSolved: challengeSolved, SubmittedAt: submission.CreatedAt}
	return nil
}

func (service *Service) resolve(tx *gorm.DB, actor model.User, trainingChallengeID string) (model.TrainingChallenge, model.ChallengeRevision, error) {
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

// progressFor loads the student's progress, creating a pending row on the
// first submission.
func (service *Service) progressFor(tx *gorm.DB, studentID, trainingChallengeID string) (model.StudentChallengeProgress, error) {
	var progress model.StudentChallengeProgress
	err := tx.First(&progress, "student_id = ? AND training_challenge_id = ?", studentID, trainingChallengeID).Error
	switch {
	case err == nil:
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&progress, "id = ?", progress.ID).Error; err != nil {
			return model.StudentChallengeProgress{}, err
		}
		return progress, nil
	case errors.Is(err, gorm.ErrRecordNotFound):
		progress = model.StudentChallengeProgress{
			StudentID: studentID, TrainingChallengeID: trainingChallengeID, Status: model.ProgressPending,
		}
		if err := tx.Create(&progress).Error; err != nil {
			return model.StudentChallengeProgress{}, err
		}
		return progress, nil
	default:
		return model.StudentChallengeProgress{}, err
	}
}

func trainingActive(training model.Training, now time.Time) bool {
	if training.Status != model.TrainingPublished {
		return false
	}
	if training.OpenAt != nil && training.OpenAt.After(now) {
		return false
	}
	if training.Deadline != nil && !training.Deadline.After(now) {
		return false
	}
	return true
}
