package instances

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"time"

	"gorm.io/gorm"
	"lure.local/server/internal/arena"
	"lure.local/server/internal/audit"
	"lure.local/server/internal/challengeasset"
	"lure.local/server/internal/challengeruntime"
	"lure.local/server/internal/deploymentplan"
	"lure.local/server/internal/flags"
	"lure.local/server/internal/model"
)

var (
	ErrForbidden               = errors.New("arena access forbidden")
	ErrNotFound                = errors.New("arena instance not found")
	ErrConflict                = errors.New("arena instance conflict")
	ErrProvider                = errors.New("arena provider failure")
	ErrCapacity                = errors.New("arena instance capacity reached")
	ErrDailyStartLimit         = errors.New("daily arena start limit reached")
	ErrAttachmentUnavailable   = errors.New("challenge attachment is unavailable")
	ErrAttachmentDownloadLimit = errors.New("attachment download limit reached")
	ErrAttachmentDownloadWait  = errors.New("attachment download interval has not elapsed")
	ErrMethodNotAllowed        = errors.New("proxy method is not allowed for this challenge")
)

const (
	FailureStartProvider      = "instance_start_failed"
	FailureCleanupProvider    = "instance_cleanup_failed"
	FailureReservationTimeout = "instance_reservation_timeout"
	FailureRuntimeLost        = "instance_runtime_lost"
	// MaxActiveInstances rejects new reservations without disturbing existing
	// student environments. It is an admission guard, never a bulk-delete trigger.
	MaxActiveInstances    = 100
	MaxDailyStudentStarts = 20
	// Once a database reservation exists, launching must reach a durable
	// running or failed state even if the browser disconnects. The provider has
	// its own tighter readiness timeout; this outer bound also covers slow
	// Kubernetes API calls without tying resource cleanup to request lifetime.
	instanceLaunchTimeout      = 2 * time.Minute
	attachmentDownloadInterval = 10 * time.Second
)

type Service struct {
	db                 *gorm.DB
	provider           arena.Provider
	assetStore         challengeasset.Store
	now                func() time.Time
	attachmentLocks    sync.Map
	staticDownloadMu   sync.Mutex
	staticDownloadLast map[string]time.Time
	cleanupWake        chan struct{}
}

// fileDownloadManifest is rendered only by the maintained generic file page.
// It intentionally contains no storage endpoint or object key.
type fileDownloadManifest struct {
	Title            string `json:"title"`
	Description      string `json:"description"`
	Task             string `json:"task"`
	Hint             string `json:"hint"`
	FileName         string `json:"fileName"`
	SizeLabel        string `json:"sizeLabel"`
	VerificationHash string `json:"verificationHash"`
}

func NewService(db *gorm.DB, provider arena.Provider) *Service {
	return &Service{db: db, provider: provider, now: time.Now, staticDownloadLast: make(map[string]time.Time), cleanupWake: make(chan struct{}, 1)}
}

func (service *Service) SetAttachmentStore(store challengeasset.Store) { service.assetStore = store }

type AttachmentDownload struct {
	FileName    string
	ContentType string
	Size        int64
	Body        io.ReadCloser
}

// OpenStaticAttachment returns a catalog attachment whose final Flag is
// embedded in the file itself. The object-store key remains server-side.
func (service *Service) OpenStaticAttachment(ctx context.Context, actor model.User, revisionID, trainingChallengeID string) (AttachmentDownload, error) {
	if service.assetStore == nil {
		return AttachmentDownload{}, fmt.Errorf("%w: attachment store is not configured", ErrAttachmentUnavailable)
	}
	// The demo runs as a single API process. Serializing attachment reads
	// prevents a burst of concurrent requests from all reaching OSS before a
	// download guard can take effect.
	var attachment model.ChallengeAttachment
	query := service.db.WithContext(ctx).Table("challenge_attachments AS attachments").
		Select("attachments.*").
		Joins("JOIN challenge_revisions AS revisions ON revisions.id = attachments.revision_id").
		Joins("JOIN challenges ON challenges.id = revisions.challenge_id").
		Where("revisions.id = ? AND revisions.type = ? AND revisions.status = ?", revisionID, model.ChallengeTypeStaticAttachment, model.RevisionPublished)
	switch actor.Role {
	case model.RoleStudent:
		now := service.now().UTC()
		query = query.Where(`
			(challenges.current_revision_id = revisions.id AND (challenges.visibility = ? OR challenges.owner_id = ?))
			OR EXISTS (
				SELECT 1 FROM training_challenges AS links
				JOIN trainings ON trainings.id = links.training_id
				JOIN classes ON classes.id = trainings.class_id
				JOIN class_memberships ON class_memberships.class_id = classes.id
				WHERE links.id = ? AND links.challenge_revision_id = revisions.id
					AND class_memberships.user_id = ? AND trainings.status = ? AND classes.archived = ?
					AND (trainings.open_at IS NULL OR trainings.open_at <= ?)
					AND (trainings.deadline IS NULL OR trainings.deadline >= ?)
			)`, model.ChallengeVisibilityPublic, actor.ID, trainingChallengeID, actor.ID, model.TrainingPublished, false, now, now)
	case model.RoleTeacher:
		query = query.Where("challenges.system_owned = ? OR challenges.owner_id = ?", true, actor.ID)
	default:
		return AttachmentDownload{}, ErrForbidden
	}
	if err := query.First(&attachment).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return AttachmentDownload{}, ErrNotFound
		}
		return AttachmentDownload{}, err
	}
	unlock := service.lockAttachment("static\x00" + actor.ID + "\x00" + revisionID)
	defer unlock()
	if !service.allowStaticAttachmentDownload(actor.ID, revisionID) {
		return AttachmentDownload{}, ErrAttachmentDownloadWait
	}
	return service.openAttachmentObject(ctx, attachment)
}

type View struct {
	ID                  string     `json:"id"`
	ProgressID          *string    `json:"progressId,omitempty"`
	ChallengeRevisionID string     `json:"challengeRevisionId"`
	Provider            string     `json:"provider"`
	Status              string     `json:"status"`
	EntryURL            string     `json:"entryUrl,omitempty"`
	StartedAt           *time.Time `json:"startedAt,omitempty"`
	ExpiresAt           *time.Time `json:"expiresAt,omitempty"`
	FailureReason       string     `json:"failureReason,omitempty"`
	FailureCode         string     `json:"failureCode,omitempty"`
}

// RuntimeSummary exposes the number of live containers belonging to a
// teacher's challenges.
type RuntimeSummary struct {
	Running       int64 `json:"running"`
	Overdue       int64 `json:"overdue"`
	CleanupFailed int64 `json:"cleanupFailed"`
}

// RuntimeInstance is the minimal operational detail a challenge owner needs
// to supervise a live student environment. It intentionally omits container
// URLs, provider references, flags, and any other sensitive instance fields.
type RuntimeInstance struct {
	ID              string     `json:"id"`
	ChallengeTitle  string     `json:"challengeTitle"`
	StudentUsername string     `json:"studentUsername"`
	StartedAt       *time.Time `json:"startedAt,omitempty"`
}

func toView(instance model.ArenaInstance) View {
	return View{
		ID: instance.ID, ProgressID: instance.ProgressID, ChallengeRevisionID: instance.ChallengeRevisionID,
		Provider: instance.Provider, Status: instance.Status, EntryURL: instance.EntryURL,
		StartedAt: instance.StartedAt, ExpiresAt: instance.ExpiresAt, FailureReason: instance.FailureReason, FailureCode: instance.FailureCode,
	}
}

func (service *Service) TeacherRuntimeSummary(ctx context.Context, actor model.User) (RuntimeSummary, error) {
	if actor.Role != model.RoleTeacher {
		return RuntimeSummary{}, ErrForbidden
	}
	base := service.db.WithContext(ctx).
		Model(&model.ArenaInstance{}).
		Joins("JOIN challenge_revisions ON challenge_revisions.id = arena_instances.challenge_revision_id").
		Joins("JOIN challenges ON challenges.id = challenge_revisions.challenge_id").
		Where("challenges.owner_id = ?", actor.ID)
	var summary RuntimeSummary
	if err := base.Where("arena_instances.status = ?", model.InstanceRunning).Count(&summary.Running).Error; err != nil {
		return RuntimeSummary{}, err
	}
	if err := base.Where("arena_instances.status = ? AND arena_instances.expires_at IS NOT NULL AND arena_instances.expires_at <= ?", model.InstanceRunning, service.now().UTC()).Count(&summary.Overdue).Error; err != nil {
		return RuntimeSummary{}, err
	}
	if err := base.Where("arena_instances.status = ?", model.InstanceCleanupFailed).Count(&summary.CleanupFailed).Error; err != nil {
		return RuntimeSummary{}, err
	}
	return summary, nil
}

// TeacherRunningInstances lists running containers for challenges owned by
// the current teacher. A teacher never sees another teacher's student data.
func (service *Service) TeacherRunningInstances(ctx context.Context, actor model.User) ([]RuntimeInstance, error) {
	if actor.Role != model.RoleTeacher {
		return nil, ErrForbidden
	}
	items := make([]RuntimeInstance, 0)
	err := service.db.WithContext(ctx).
		Table("arena_instances").
		Select("arena_instances.id, challenge_revisions.title AS challenge_title, users.username AS student_username, arena_instances.started_at").
		Joins("JOIN challenge_revisions ON challenge_revisions.id = arena_instances.challenge_revision_id").
		Joins("JOIN challenges ON challenges.id = challenge_revisions.challenge_id").
		Joins("JOIN users ON users.id = arena_instances.owner_id").
		Where("challenges.owner_id = ? AND arena_instances.status = ?", actor.ID, model.InstanceRunning).
		Order("arena_instances.started_at ASC").
		Scan(&items).Error
	if err != nil {
		return nil, err
	}
	return items, nil
}

// Create runs the launch in three phases so the slow container operation never
// holds a SQLite write lock:
//  1. tx: authorize, resolve/create progress, generate dynamic flag, reserve a
//     pending instance row after asserting no active instance exists;
//  2. no tx: call the provider (pulls image, starts container);
//  3. tx: record running details, or mark failed. If the second tx fails after
//     the container is up, the container is destroyed to avoid an orphan.
func (service *Service) Create(ctx context.Context, actor model.User, trainingChallengeID string) (View, error) {
	if actor.Role != model.RoleStudent {
		return View{}, ErrForbidden
	}
	reservation, err := service.reserve(ctx, actor, trainingChallengeID)
	if err != nil {
		return View{}, err
	}

	instance, err := service.launchReserved(ctx, reservation)
	if err != nil {
		return View{}, err
	}
	return toView(instance), nil
}

func (service *Service) markCustomImageTested(ctx context.Context, instanceID string) error {
	return service.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var instance model.ArenaInstance
		if err := tx.First(&instance, "id = ? AND status = ?", instanceID, model.InstanceRunning).Error; err != nil {
			return err
		}
		return tx.Model(&model.ChallengeRevision{}).
			Where("id = ? AND runtime_template = ? AND status = ?", instance.ChallengeRevisionID, deploymentplan.RuntimeCustomImage, model.RevisionDraft).
			Update("tested_at", service.now().UTC()).Error
	})
}

// CreatePracticeInstance launches a public catalog challenge without creating
// training progress. Its per-attempt Flag hash lives only on the instance, so
// free practice can be judged without affecting course progress or learning evidence.
func (service *Service) CreatePracticeInstance(ctx context.Context, actor model.User, challengeID, revisionID string) (View, error) {
	if actor.Role != model.RoleStudent {
		return View{}, ErrForbidden
	}
	challengeID, revisionID = strings.TrimSpace(challengeID), strings.TrimSpace(revisionID)
	var existing model.ArenaInstance
	err := service.db.WithContext(ctx).
		Model(&model.ArenaInstance{}).
		Joins("JOIN challenge_revisions ON challenge_revisions.id = arena_instances.challenge_revision_id").
		Where("arena_instances.owner_id = ? AND arena_instances.challenge_revision_id = ? AND challenge_revisions.challenge_id = ?", actor.ID, revisionID, challengeID).
		Where("arena_instances.progress_id IS NULL AND arena_instances.status = ?", model.InstanceRunning).
		First(&existing).Error
	if err == nil {
		return toView(existing), nil
	}
	if !errors.Is(err, gorm.ErrRecordNotFound) {
		return View{}, err
	}
	var reserved reservation
	err = service.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := service.assertGlobalCapacity(tx); err != nil {
			return err
		}
		if challengeID == "" || revisionID == "" {
			return ErrNotFound
		}
		var challenge model.Challenge
		if err := tx.First(&challenge, "id = ?", challengeID).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrNotFound
			}
			return err
		}
		if challenge.Visibility != model.ChallengeVisibilityPublic && challenge.OwnerID != actor.ID {
			return ErrNotFound
		}
		if challenge.CurrentRevisionID == nil || *challenge.CurrentRevisionID != revisionID {
			return ErrNotFound
		}
		var revision model.ChallengeRevision
		if err := tx.First(&revision, "id = ? AND challenge_id = ? AND status = ?", revisionID, challengeID, model.RevisionPublished).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrNotFound
			}
			return err
		}
		if revision.Type != model.ChallengeTypeDynamicContainer || strings.TrimSpace(revision.Image) == "" || revision.ExposePort <= 0 {
			return ErrConflict
		}
		if err := service.assertNoActiveInstance(tx, "challenge_revision_id = ? AND owner_id = ? AND progress_id IS NULL", revision.ID, actor.ID); err != nil {
			return err
		}
		if err := service.claimDailyStart(tx, actor.ID); err != nil {
			return err
		}
		asset, err := service.runtimeAsset(tx, revision.ID)
		if err != nil {
			return err
		}
		flag, err := flags.Generate()
		if err != nil {
			return err
		}
		instance := model.ArenaInstance{
			OwnerID: actor.ID, ChallengeRevisionID: revision.ID, DynamicFlagHash: flags.Hash(flag),
			Provider: service.provider.Name(), Status: model.InstancePending,
		}
		if err := tx.Create(&instance).Error; err != nil {
			return err
		}
		if err := service.bindProviderRef(tx, &instance); err != nil {
			return err
		}
		reserved.instanceID = instance.ID
		reserved.spec = specFor(instance.ID, revision, flag)
		if err := attachRuntimeAsset(tx, &reserved.spec, revision, asset, flag); err != nil {
			return err
		}
		return audit.Record(ctx, tx, &actor.ID, "arena.practice_instance_reserve", "arena_instance", instance.ID, "")
	})
	if err != nil {
		return View{}, err
	}
	instance, err := service.launchReserved(ctx, reserved)
	if err != nil {
		return View{}, err
	}
	return toView(instance), nil
}

type reservation struct {
	instanceID string
	spec       arena.InstanceSpec
}

func (service *Service) launchReserved(ctx context.Context, reserved reservation) (model.ArenaInstance, error) {
	launchCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), instanceLaunchTimeout)
	defer cancel()

	handle, createErr := service.provider.Create(launchCtx, reserved.spec)
	if createErr != nil {
		service.markFailed(launchCtx, reserved.instanceID, FailureStartProvider, createErr.Error())
		return model.ArenaInstance{}, ErrProvider
	}
	instance, err := service.finalize(launchCtx, reserved.instanceID, handle)
	if err != nil {
		// Compensate: the container is live but we could not persist it. The
		// reservation must also be released so a retry is not blocked.
		_ = service.provider.Delete(context.WithoutCancel(launchCtx), handle.ProviderRef)
		service.markFailed(launchCtx, reserved.instanceID, FailureStartProvider, err.Error())
		return model.ArenaInstance{}, err
	}
	return instance, nil
}

func (service *Service) reserve(ctx context.Context, actor model.User, trainingChallengeID string) (reservation, error) {
	var result reservation
	err := service.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := service.assertGlobalCapacity(tx); err != nil {
			return err
		}
		trainingChallenge, revision, err := service.resolveTraining(tx, actor, trainingChallengeID)
		if err != nil {
			return err
		}
		if revision.Type == model.ChallengeTypeStaticAttachment || revision.Type == model.ChallengeTypeURL {
			return ErrConflict
		}
		progress, flag, err := service.ensureProgress(tx, actor.ID, trainingChallenge, revision)
		if err != nil {
			return err
		}
		// A solved challenge stays solved; its container may not be relaunched.
		if progress.Status == model.ProgressSolved {
			return ErrConflict
		}
		if err := service.assertNoActiveInstance(tx, "progress_id = ?", progress.ID); err != nil {
			return err
		}
		if err := service.claimDailyStart(tx, actor.ID); err != nil {
			return err
		}
		instance := model.ArenaInstance{
			ProgressID: &progress.ID, OwnerID: actor.ID, ChallengeRevisionID: revision.ID,
			Provider: service.provider.Name(), Status: model.InstancePending,
		}
		if err := tx.Create(&instance).Error; err != nil {
			return err
		}
		if err := service.bindProviderRef(tx, &instance); err != nil {
			return err
		}
		result = reservation{
			instanceID: instance.ID,
			spec:       specFor(instance.ID, revision, flag),
		}
		if asset, err := service.runtimeAsset(tx, revision.ID); err != nil {
			return err
		} else if err := attachRuntimeAsset(tx, &result.spec, revision, asset, flag); err != nil {
			return err
		}
		return audit.Record(ctx, tx, &actor.ID, "arena.instance_reserve", "arena_instance", instance.ID, "")
	})
	return result, err
}

func (service *Service) finalize(ctx context.Context, instanceID string, handle arena.InstanceHandle) (model.ArenaInstance, error) {
	var instance model.ArenaInstance
	err := service.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.First(&instance, "id = ?", instanceID).Error; err != nil {
			return err
		}
		expectedRef := strings.TrimSpace(service.provider.ReferenceForInstance(instanceID))
		if expectedRef == "" || strings.TrimSpace(handle.ProviderRef) != expectedRef {
			return errors.New("arena provider returned a non-deterministic reference")
		}
		started := handle.StartedAt
		expires := handle.ExpiresAt
		providerRef := handle.ProviderRef
		instance.Status = model.InstanceRunning
		instance.ProviderRef = &providerRef
		instance.EntryURL = handle.EntryURL
		instance.StartedAt = &started
		instance.ExpiresAt = &expires
		result := tx.Model(&model.ArenaInstance{}).
			Where("id = ? AND status = ?", instanceID, model.InstancePending).
			Updates(map[string]any{
				"status": instance.Status, "provider_ref": instance.ProviderRef, "entry_url": instance.EntryURL,
				"started_at": instance.StartedAt, "expires_at": instance.ExpiresAt,
			})
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected == 0 {
			return ErrConflict
		}
		return nil
	})
	return instance, err
}

// bindProviderRef records the deterministic cleanup target in the same
// transaction as the reservation. A crash during provider.Create can then be
// recovered from this database row without scanning unrelated cloud resources.
func (service *Service) bindProviderRef(tx *gorm.DB, instance *model.ArenaInstance) error {
	providerRef := strings.TrimSpace(service.provider.ReferenceForInstance(instance.ID))
	if providerRef == "" {
		return errors.New("arena provider returned an empty deterministic reference")
	}
	instance.ProviderRef = &providerRef
	return tx.Model(instance).Update("provider_ref", providerRef).Error
}

// markFailed releases a reservation whose container never came up. It
// deliberately detaches from the caller's context: the usual reason we get
// here is that the request was cancelled or timed out mid-launch, and reusing
// that dead context would fail the write and strand the row in pending.
func (service *Service) markFailed(ctx context.Context, instanceID, code, reason string) {
	if len(reason) > 480 {
		reason = reason[:480]
	}
	if err := service.db.WithContext(context.WithoutCancel(ctx)).Model(&model.ArenaInstance{}).
		Where("id = ? AND status = ?", instanceID, model.InstancePending).
		Updates(map[string]any{"status": model.InstanceFailed, "failure_code": code, "failure_reason": reason}).Error; err != nil {
		slog.Warn("mark arena instance failed", "instanceId", instanceID, "error", err)
	}
}

// CreateTestInstance launches a verification container for the challenge owner.
// It is not tied to a student progress row, so ProgressID stays null.
func (service *Service) CreateTestInstance(ctx context.Context, actor model.User, challengeID, revisionID string) (View, error) {
	if actor.Role != model.RoleTeacher {
		return View{}, ErrForbidden
	}
	var reservation reservation
	err := service.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := service.assertGlobalCapacity(tx); err != nil {
			return err
		}
		var revision model.ChallengeRevision
		if err := tx.First(&revision, "id = ? AND challenge_id = ?", revisionID, challengeID).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrNotFound
			}
			return err
		}
		var challenge model.Challenge
		if err := tx.First(&challenge, "id = ?", challengeID).Error; err != nil {
			return err
		}
		// Built-in catalog challenges are shared by every teacher. Their
		// OwnerID points at the catalog owner for data integrity, not at the
		// teacher currently testing the challenge.
		if !challenge.SystemOwned && challenge.OwnerID != actor.ID {
			return ErrForbidden
		}
		if revision.Type == model.ChallengeTypeStaticAttachment || revision.Type == model.ChallengeTypeURL {
			return ErrConflict
		}
		if err := service.assertNoActiveInstance(tx, "challenge_revision_id = ? AND owner_id = ? AND progress_id IS NULL", revision.ID, actor.ID); err != nil {
			return err
		}
		flag := ""
		if revision.Type == model.ChallengeTypeDynamicContainer {
			generated, genErr := flags.Generate()
			if genErr != nil {
				return genErr
			}
			flag = generated
		}
		instance := model.ArenaInstance{
			OwnerID: actor.ID, ChallengeRevisionID: revision.ID,
			Provider: service.provider.Name(), Status: model.InstancePending,
		}
		if flag != "" {
			// A teacher test uses its own generated Flag. Retain only its hash so
			// the same no-record submission path used by standalone practice can
			// verify it without exposing or persisting the plaintext.
			instance.DynamicFlagHash = flags.Hash(flag)
		}
		if err := tx.Create(&instance).Error; err != nil {
			return err
		}
		if err := service.bindProviderRef(tx, &instance); err != nil {
			return err
		}
		reservation.instanceID = instance.ID
		reservation.spec = specFor(instance.ID, revision, flag)
		if asset, err := service.runtimeAsset(tx, revision.ID); err != nil {
			return err
		} else if err := attachRuntimeAsset(tx, &reservation.spec, revision, asset, flag); err != nil {
			return err
		}
		return audit.Record(ctx, tx, &actor.ID, "arena.test_instance_reserve", "arena_instance", instance.ID, "")
	})
	if err != nil {
		return View{}, err
	}
	instance, err := service.launchReserved(ctx, reservation)
	if err != nil {
		return View{}, err
	}
	// A running teacher test proves that the exact draft reached the configured
	// provider. Draft edits clear this mark before any later publication.
	verifyCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	if err := service.markCustomImageTested(verifyCtx, instance.ID); err != nil {
		return View{}, err
	}
	return toView(instance), nil
}

// Get returns an instance if the actor owns it or teaches its challenge.
func (service *Service) Get(ctx context.Context, actor model.User, instanceID string) (View, error) {
	instance, err := service.authorizedInstance(service.db.WithContext(ctx), actor, instanceID)
	if err != nil {
		return View{}, err
	}
	return toView(instance), nil
}

// Renew extends a running instance up to twice the configured default lifetime.
func (service *Service) Renew(ctx context.Context, actor model.User, instanceID string) (View, error) {
	var updated model.ArenaInstance
	err := service.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		instance, err := service.authorizedInstance(tx, actor, instanceID)
		if err != nil {
			return err
		}
		if instance.OwnerID != actor.ID || instance.Status != model.InstanceRunning || instance.StartedAt == nil {
			return ErrConflict
		}
		var revision model.ChallengeRevision
		if err := tx.First(&revision, "id = ?", instance.ChallengeRevisionID).Error; err != nil {
			return err
		}
		lifetime := lifetimeForDifficulty(revision.Difficulty)
		// A solved challenge's instance is pending auto-destroy; refuse to
		// extend its lifetime.
		if instance.ProgressID != nil {
			var progress model.StudentChallengeProgress
			if err := tx.First(&progress, "id = ?", *instance.ProgressID).Error; err != nil {
				return err
			}
			if progress.Status == model.ProgressSolved {
				return ErrConflict
			}
		}
		maxLifetime := 2 * lifetime
		// Extend from the current expiry, not merely from the current clock.
		// On platforms with a coarse clock, an immediate renewal can observe
		// the exact same tick as creation; now+lifetime would then equal the
		// existing expiry and incorrectly return ErrConflict. Extending the
		// remaining lease also matches the API contract's two-lifetime cap.
		base := service.now().UTC()
		if instance.ExpiresAt != nil && instance.ExpiresAt.After(base) {
			base = *instance.ExpiresAt
		}
		newExpiry := base.Add(lifetime)
		cap := instance.StartedAt.Add(maxLifetime)
		if newExpiry.After(cap) {
			newExpiry = cap
		}
		if instance.ExpiresAt != nil && !newExpiry.After(*instance.ExpiresAt) {
			return ErrConflict
		}
		instance.ExpiresAt = &newExpiry
		if err := tx.Model(&instance).Update("expires_at", newExpiry).Error; err != nil {
			return err
		}
		updated = instance
		return audit.Record(ctx, tx, &actor.ID, "arena.instance_renew", "arena_instance", instance.ID, "")
	})
	if err != nil {
		return View{}, err
	}
	return toView(updated), nil
}

// Destroy tears down a container owned by the current user or by the teacher
// who owns its challenge. Teacher-initiated stops remain fully audit logged.
func (service *Service) Destroy(ctx context.Context, actor model.User, instanceID string) error {
	var providerRef string
	claimed := false
	err := service.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		instance, err := service.authorizedInstance(tx, actor, instanceID)
		if err != nil {
			return err
		}
		// A pagehide beacon can race with the explicit close button. Once a
		// cleanup has already been claimed, do not issue a second provider
		// deletion. Terminal states are idempotent as well.
		if instance.Status == model.InstanceDeleting || instance.Status == model.InstanceDestroyed ||
			instance.Status == model.InstanceExpired || instance.Status == model.InstanceFailed {
			return nil
		}
		if instance.ProviderRef != nil {
			providerRef = *instance.ProviderRef
		}
		result := tx.Model(&instance).
			Where("status IN ?", []string{model.InstancePending, model.InstanceRunning, model.InstanceCleanupFailed}).
			Updates(map[string]any{"status": model.InstanceDeleting, "cleanup_reason": "manual", "failure_code": "", "failure_reason": ""})
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected == 0 {
			return nil
		}
		claimed = true
		return audit.Record(ctx, tx, &actor.ID, "arena.instance_destroy", "arena_instance", instance.ID, "")
	})
	if err != nil {
		return err
	}
	if !claimed {
		return nil
	}
	// Browser disconnects cancel request.Context. Container cleanup must remain
	// durable after the client is gone; the provider adds its own 30s bound.
	return service.finishCleanup(context.WithoutCancel(ctx), instanceID, providerRef)
}

// DestroyForProgress durably queues cleanup after a correct training Flag.
// Marking the instance deleting immediately revokes access; the reconciler
// handles provider latency and retries without delaying the judgement.
// Authorization already happened at the submission boundary.
func (service *Service) DestroyForProgress(ctx context.Context, progressID string) error {
	var instanceID string
	err := service.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var instance model.ArenaInstance
		err := tx.
			Where("progress_id = ?", progressID).
			Where("status IN ?", []string{model.InstancePending, model.InstanceRunning}).
			First(&instance).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil
		}
		if err != nil {
			return err
		}
		claim := tx.Model(&instance).Where("status IN ?", []string{model.InstancePending, model.InstanceRunning}).
			Updates(map[string]any{"status": model.InstanceDeleting, "cleanup_reason": "solved", "failure_code": "", "failure_reason": ""})
		if claim.Error != nil {
			return claim.Error
		}
		if claim.RowsAffected == 0 {
			return nil
		}
		instanceID = instance.ID
		return audit.Record(ctx, tx, nil, "arena.instance_auto_destroy", "arena_instance", instance.ID, "solved")
	})
	if err != nil {
		return err
	}
	if instanceID == "" {
		return nil
	}
	service.wakeCleanup()
	return nil
}

// DestroyForInstance durably queues standalone practice cleanup after a
// correct Flag. Submission already verified owner and running state.
func (service *Service) DestroyForInstance(ctx context.Context, instanceID string) error {
	claimed := false
	err := service.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var instance model.ArenaInstance
		err := tx.Where("id = ? AND progress_id IS NULL", strings.TrimSpace(instanceID)).First(&instance).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil
		}
		if err != nil {
			return err
		}
		if instance.Status != model.InstancePending && instance.Status != model.InstanceRunning {
			return nil
		}
		claim := tx.Model(&instance).Where("status IN ?", []string{model.InstancePending, model.InstanceRunning}).
			Updates(map[string]any{"status": model.InstanceDeleting, "cleanup_reason": "solved", "failure_code": "", "failure_reason": ""})
		if claim.Error != nil {
			return claim.Error
		}
		if claim.RowsAffected == 0 {
			return nil
		}
		claimed = true
		return audit.Record(ctx, tx, nil, "arena.practice_instance_auto_destroy", "arena_instance", instance.ID, "solved")
	})
	if err != nil {
		return err
	}
	if !claimed {
		return nil
	}
	service.wakeCleanup()
	return nil
}

func (service *Service) wakeCleanup() {
	// The database is the queue; coalescing wakeups never drops a cleanup job.
	select {
	case service.cleanupWake <- struct{}{}:
	default:
	}
}

// finishCleanup is shared by manual, solved and timed expiry paths. A failed
// Kubernetes deletion remains visible and retryable instead of being reported
// as destroyed while the container is still alive.
func (service *Service) finishCleanup(ctx context.Context, instanceID, providerRef string) error {
	if providerRef != "" {
		if err := service.provider.Delete(ctx, providerRef); err != nil && !errors.Is(err, arena.ErrNotFound) {
			reason := err.Error()
			if len(reason) > 480 {
				reason = reason[:480]
			}
			_ = service.db.WithContext(context.WithoutCancel(ctx)).Model(&model.ArenaInstance{}).Where("id = ?", instanceID).
				Updates(map[string]any{"status": model.InstanceCleanupFailed, "failure_code": FailureCleanupProvider, "failure_reason": reason}).Error
			return ErrProvider
		}
	}
	var instance model.ArenaInstance
	if err := service.db.WithContext(context.WithoutCancel(ctx)).First(&instance, "id = ?", instanceID).Error; err != nil {
		return err
	}
	status := model.InstanceDestroyed
	updates := map[string]any{}
	switch instance.CleanupReason {
	case "expired":
		status = model.InstanceExpired
	case "reservation_timeout":
		status = model.InstanceFailed
		updates["failure_code"] = FailureReservationTimeout
		updates["failure_reason"] = "reservation timed out"
	case "runtime_lost":
		status = model.InstanceFailed
		updates["failure_code"] = FailureRuntimeLost
		reason := instance.FailureReason
		if reason == "" || instance.FailureCode == FailureCleanupProvider {
			reason = "runtime container is no longer available"
		}
		updates["failure_reason"] = reason
	}
	updates["status"] = status
	if status != model.InstanceFailed {
		updates["failure_code"] = ""
		updates["failure_reason"] = ""
	}
	return service.db.WithContext(context.WithoutCancel(ctx)).Model(&instance).Updates(updates).Error
}

func (service *Service) authorizedInstance(db *gorm.DB, actor model.User, instanceID string) (model.ArenaInstance, error) {
	var instance model.ArenaInstance
	if err := db.First(&instance, "id = ?", instanceID).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return model.ArenaInstance{}, ErrNotFound
		}
		return model.ArenaInstance{}, err
	}
	switch actor.Role {
	case model.RoleStudent:
		if instance.OwnerID != actor.ID {
			return model.ArenaInstance{}, ErrForbidden
		}
		return instance, nil
	case model.RoleTeacher:
		// A teacher's own test instance is allowed even for a built-in
		// challenge whose catalog OwnerID belongs to another teacher. Test
		// instances have no progress row, so this does not expose a student's
		// system-challenge environment.
		if instance.OwnerID == actor.ID && instance.ProgressID == nil {
			return instance, nil
		}
		var count int64
		if err := db.Model(&model.ChallengeRevision{}).
			Joins("JOIN challenges ON challenges.id = challenge_revisions.challenge_id").
			Where("challenge_revisions.id = ? AND challenges.owner_id = ?", instance.ChallengeRevisionID, actor.ID).
			Count(&count).Error; err != nil {
			return model.ArenaInstance{}, err
		}
		if count == 0 {
			return model.ArenaInstance{}, ErrForbidden
		}
		return instance, nil
	default:
		return model.ArenaInstance{}, ErrForbidden
	}
}

// Content returns the single-file page from the running container. The
// provider call happens after authorization and outside a database
// transaction, so a slow Kubernetes API request cannot hold a SQLite lock.
func (service *Service) Content(ctx context.Context, actor model.User, instanceID string) ([]byte, error) {
	instance, err := service.runningInstance(ctx, actor, instanceID)
	if err != nil {
		return nil, err
	}
	contentProvider, ok := service.provider.(arena.ContentProvider)
	if !ok {
		return nil, ErrProvider
	}
	content, err := contentProvider.FetchContent(ctx, *instance.ProviderRef)
	if errors.Is(err, arena.ErrNotFound) {
		return nil, ErrNotFound
	}
	if err != nil || len(content) == 0 || len(content) > 1<<20 {
		return nil, ErrProvider
	}
	return content, nil
}

func (service *Service) RuntimeTemplate(ctx context.Context, actor model.User, instanceID string) (string, error) {
	instance, err := service.runningInstance(ctx, actor, instanceID)
	if err != nil {
		return "", err
	}
	var revision model.ChallengeRevision
	if err := service.db.WithContext(ctx).Select("runtime_template", "proxy_methods").First(&revision, "id = ?", instance.ChallengeRevisionID).Error; err != nil {
		return "", err
	}
	return normalizedRevisionRuntime(revision.RuntimeTemplate), nil
}

func (service *Service) Proxy(ctx context.Context, actor model.User, instanceID string, input arena.HTTPRequest) (arena.HTTPResponse, error) {
	instance, err := service.runningInstance(ctx, actor, instanceID)
	if err != nil {
		return arena.HTTPResponse{}, err
	}
	var revision model.ChallengeRevision
	if err := service.db.WithContext(ctx).Select("runtime_template").First(&revision, "id = ?", instance.ChallengeRevisionID).Error; err != nil {
		return arena.HTTPResponse{}, err
	}
	runtimeTemplate := normalizedRevisionRuntime(revision.RuntimeTemplate)
	if runtimeTemplate != deploymentplan.RuntimeBasicWeb && runtimeTemplate != deploymentplan.RuntimeFileDownload && runtimeTemplate != deploymentplan.RuntimeCustomImage {
		return arena.HTTPResponse{}, ErrConflict
	}
	if !proxyMethodAllowed(proxyMethodsForRevision(revision), input.Method) {
		return arena.HTTPResponse{}, ErrMethodNotAllowed
	}
	proxyProvider, ok := service.provider.(arena.HTTPProxyProvider)
	if !ok {
		return arena.HTTPResponse{}, ErrProvider
	}
	response, err := proxyProvider.ProxyHTTP(ctx, *instance.ProviderRef, input)
	if errors.Is(err, arena.ErrNotFound) {
		return arena.HTTPResponse{}, ErrNotFound
	}
	if err != nil || (len(response.Body) == 0 && !strings.EqualFold(input.Method, "HEAD")) || len(response.Body) > 1<<20 || response.StatusCode < 200 || response.StatusCode > 599 {
		return arena.HTTPResponse{}, ErrProvider
	}
	return response, nil
}

// AllowedProxyMethods exposes the reviewed method set to the HTTP boundary so
// it can return a correct Allow header before reading a request body.
func (service *Service) AllowedProxyMethods(ctx context.Context, actor model.User, instanceID string) ([]string, error) {
	instance, err := service.runningInstance(ctx, actor, instanceID)
	if err != nil {
		return nil, err
	}
	var revision model.ChallengeRevision
	if err := service.db.WithContext(ctx).Select("runtime_template", "proxy_methods").First(&revision, "id = ?", instance.ChallengeRevisionID).Error; err != nil {
		return nil, err
	}
	runtimeTemplate := normalizedRevisionRuntime(revision.RuntimeTemplate)
	if runtimeTemplate != deploymentplan.RuntimeBasicWeb && runtimeTemplate != deploymentplan.RuntimeFileDownload && runtimeTemplate != deploymentplan.RuntimeCustomImage {
		return nil, ErrConflict
	}
	return proxyMethodsForRevision(revision), nil
}

func proxyMethodsForRevision(revision model.ChallengeRevision) []string {
	legacyDefaults := []string{http.MethodGet, http.MethodHead, http.MethodPost}
	if normalizedRevisionRuntime(revision.RuntimeTemplate) == deploymentplan.RuntimeFileDownload {
		legacyDefaults = []string{http.MethodGet, http.MethodHead}
	}
	seen := make(map[string]struct{}, len(arena.SupportedProxyMethods))
	for _, raw := range strings.Split(revision.ProxyMethods, ",") {
		method := strings.ToUpper(strings.TrimSpace(raw))
		if arena.IsSupportedProxyMethod(method) {
			seen[method] = struct{}{}
		}
	}
	if len(seen) == 0 {
		return legacyDefaults
	}
	methods := make([]string, 0, len(seen))
	for _, method := range arena.SupportedProxyMethods {
		if _, allowed := seen[method]; allowed {
			methods = append(methods, method)
		}
	}
	return methods
}

func proxyMethodAllowed(allowed []string, value string) bool {
	method := strings.ToUpper(strings.TrimSpace(value))
	for _, candidate := range allowed {
		if method == candidate {
			return true
		}
	}
	return false
}

// OpenAttachment is only reached through the running instance's generic file
// page.  The object-store key stays server-side; users receive only bytes.
func (service *Service) OpenAttachment(ctx context.Context, actor model.User, instanceID string) (AttachmentDownload, error) {
	if service.assetStore == nil {
		return AttachmentDownload{}, fmt.Errorf("%w: attachment store is not configured", ErrAttachmentUnavailable)
	}
	// Claiming the download happens after the object is validated, so keep the
	// pre-check and the OSS read in one critical section. This avoids N
	// concurrent requests each reading the same object before only one of them
	// wins the guarded database update.
	unlock := service.lockAttachment("instance\x00" + instanceID)
	defer unlock()
	var attachment model.ChallengeAttachment
	var expectedSize int64
	err := service.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		instance, err := service.authorizedInstance(tx, actor, instanceID)
		if err != nil {
			return err
		}
		if instance.Status != model.InstanceRunning {
			return ErrConflict
		}
		var revision model.ChallengeRevision
		if err := tx.Select("runtime_template").First(&revision, "id = ?", instance.ChallengeRevisionID).Error; err != nil {
			return err
		}
		if normalizedRevisionRuntime(revision.RuntimeTemplate) != deploymentplan.RuntimeFileDownload {
			return ErrNotFound
		}
		if err := tx.First(&attachment, "revision_id = ?", instance.ChallengeRevisionID).Error; err != nil {
			return fmt.Errorf("%w: load attachment metadata: %v", ErrAttachmentUnavailable, err)
		}
		now := service.now().UTC()
		if instance.AttachmentDownloads >= 3 {
			return ErrAttachmentDownloadLimit
		}
		if instance.LastAttachmentDownloadAt != nil && now.Sub(*instance.LastAttachmentDownloadAt) < attachmentDownloadInterval {
			return ErrAttachmentDownloadWait
		}
		expectedSize = attachment.SizeBytes
		return nil
	})
	if err != nil {
		return AttachmentDownload{}, err
	}
	object, err := service.assetStore.Open(ctx, attachment.StoragePath)
	if err != nil {
		return AttachmentDownload{}, fmt.Errorf("%w: open object storage attachment: %v", ErrAttachmentUnavailable, err)
	}
	if object.Size <= 0 || object.Size > 20<<20 || (expectedSize > 0 && object.Size != expectedSize) {
		_ = object.Body.Close()
		return AttachmentDownload{}, fmt.Errorf("%w: object size %d does not match expected size %d", ErrAttachmentUnavailable, object.Size, expectedSize)
	}
	// Verify the bytes before counting the download or exposing them. Object
	// storage metadata alone cannot detect an overwritten object with the same
	// size. The catalog's 20 MiB attachment ceiling keeps this bounded.
	payload, readErr := io.ReadAll(io.LimitReader(object.Body, object.Size+1))
	closeErr := object.Body.Close()
	if readErr != nil || closeErr != nil || int64(len(payload)) != object.Size {
		return AttachmentDownload{}, fmt.Errorf("%w: read attachment contents", ErrAttachmentUnavailable)
	}
	digest := sha256.Sum256(payload)
	if !strings.EqualFold(hex.EncodeToString(digest[:]), attachment.SHA256) {
		return AttachmentDownload{}, fmt.Errorf("%w: object SHA-256 does not match catalog metadata", ErrAttachmentUnavailable)
	}
	if err := service.recordAttachmentDownload(ctx, actor, instanceID); err != nil {
		return AttachmentDownload{}, err
	}
	contentType := strings.TrimSpace(attachment.ContentType)
	if contentType == "" {
		contentType = strings.TrimSpace(object.ContentType)
	}
	if contentType == "" {
		contentType = "application/octet-stream"
	}
	return AttachmentDownload{FileName: attachment.FileName, ContentType: contentType, Size: object.Size, Body: io.NopCloser(bytes.NewReader(payload))}, nil
}

// lockAttachment serializes reads for one logical attachment consumer. This
// keeps concurrent requests for the same instance from all reaching OSS while
// still allowing unrelated downloads to proceed independently.
func (service *Service) lockAttachment(key string) func() {
	value, _ := service.attachmentLocks.LoadOrStore(key, &sync.Mutex{})
	mutex := value.(*sync.Mutex)
	mutex.Lock()
	return mutex.Unlock
}

// allowStaticAttachmentDownload is a small process-local circuit breaker for
// the legacy static-attachment endpoint. It is intentionally conservative for
// the demo: one attempt per actor and revision every 10 seconds.
func (service *Service) allowStaticAttachmentDownload(actorID, revisionID string) bool {
	now := service.now().UTC()
	key := actorID + "\x00" + revisionID
	service.staticDownloadMu.Lock()
	defer service.staticDownloadMu.Unlock()
	if service.staticDownloadLast == nil {
		service.staticDownloadLast = make(map[string]time.Time)
	}
	if last, ok := service.staticDownloadLast[key]; ok && now.Sub(last) < attachmentDownloadInterval {
		return false
	}
	service.staticDownloadLast[key] = now
	return true
}

func (service *Service) openAttachmentObject(ctx context.Context, attachment model.ChallengeAttachment) (AttachmentDownload, error) {
	object, err := service.assetStore.Open(ctx, attachment.StoragePath)
	if err != nil {
		return AttachmentDownload{}, fmt.Errorf("%w: open object storage attachment: %v", ErrAttachmentUnavailable, err)
	}
	if object.Size <= 0 || object.Size > 20<<20 || object.Size != attachment.SizeBytes {
		_ = object.Body.Close()
		return AttachmentDownload{}, fmt.Errorf("%w: object size %d does not match expected size %d", ErrAttachmentUnavailable, object.Size, attachment.SizeBytes)
	}
	payload, readErr := io.ReadAll(io.LimitReader(object.Body, object.Size+1))
	closeErr := object.Body.Close()
	if readErr != nil || closeErr != nil || int64(len(payload)) != object.Size {
		return AttachmentDownload{}, fmt.Errorf("%w: read attachment contents", ErrAttachmentUnavailable)
	}
	digest := sha256.Sum256(payload)
	if !strings.EqualFold(hex.EncodeToString(digest[:]), attachment.SHA256) {
		return AttachmentDownload{}, fmt.Errorf("%w: object SHA-256 does not match catalog metadata", ErrAttachmentUnavailable)
	}
	contentType := strings.TrimSpace(attachment.ContentType)
	if contentType == "" {
		contentType = strings.TrimSpace(object.ContentType)
	}
	if contentType == "" {
		contentType = "application/octet-stream"
	}
	return AttachmentDownload{FileName: attachment.FileName, ContentType: contentType, Size: object.Size, Body: io.NopCloser(bytes.NewReader(payload))}, nil
}

// recordAttachmentDownload claims one download only after object storage has
// successfully opened and validated the attachment. The guarded update keeps
// concurrent requests from bypassing the count or interval limits.
func (service *Service) recordAttachmentDownload(ctx context.Context, actor model.User, instanceID string) error {
	now := service.now().UTC()
	result := service.db.WithContext(ctx).Model(&model.ArenaInstance{}).
		Where("id = ? AND status = ? AND attachment_downloads < ? AND (last_attachment_download_at IS NULL OR last_attachment_download_at <= ?)",
			instanceID, model.InstanceRunning, 3, now.Add(-attachmentDownloadInterval)).
		Updates(map[string]any{
			"attachment_downloads":        gorm.Expr("attachment_downloads + 1"),
			"last_attachment_download_at": now,
		})
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected == 1 {
		return nil
	}
	instance, err := service.authorizedInstance(service.db.WithContext(ctx), actor, instanceID)
	if err != nil {
		return err
	}
	if instance.Status != model.InstanceRunning {
		return ErrConflict
	}
	if instance.AttachmentDownloads >= 3 {
		return ErrAttachmentDownloadLimit
	}
	if instance.LastAttachmentDownloadAt != nil && now.Sub(*instance.LastAttachmentDownloadAt) < attachmentDownloadInterval {
		return ErrAttachmentDownloadWait
	}
	return ErrConflict
}

func (service *Service) runningInstance(ctx context.Context, actor model.User, instanceID string) (model.ArenaInstance, error) {
	instance, err := service.authorizedInstance(service.db.WithContext(ctx), actor, instanceID)
	if err != nil {
		return model.ArenaInstance{}, err
	}
	if instance.Status != model.InstanceRunning || instance.ProviderRef == nil || *instance.ProviderRef == "" {
		return model.ArenaInstance{}, ErrConflict
	}
	return instance, nil
}

func (service *Service) assertNoActiveInstance(tx *gorm.DB, query string, args ...any) error {
	var active int64
	if err := tx.Model(&model.ArenaInstance{}).
		Where(query, args...).
		Where("status IN ?", []string{model.InstancePending, model.InstanceRunning}).
		Count(&active).Error; err != nil {
		return err
	}
	if active > 0 {
		return ErrConflict
	}
	return nil
}

// assertGlobalCapacity runs inside the same SQLite transaction that reserves
// an instance. That makes the cap effective even when many launch requests
// arrive at once: only one request can observe a remaining slot and insert its
// pending row at a time.
func (service *Service) assertGlobalCapacity(tx *gorm.DB) error {
	var active int64
	if err := tx.Model(&model.ArenaInstance{}).
		Where("status IN ?", []string{
			model.InstancePending,
			model.InstanceRunning,
			model.InstanceDeleting,
			model.InstanceCleanupFailed,
		}).
		Count(&active).Error; err != nil {
		return err
	}
	if active >= MaxActiveInstances {
		return ErrCapacity
	}
	return nil
}

func (service *Service) claimDailyStart(tx *gorm.DB, studentID string) error {
	if tx == nil || strings.TrimSpace(studentID) == "" {
		return ErrConflict
	}
	location, err := time.LoadLocation("Asia/Shanghai")
	if err != nil {
		return err
	}
	day := service.now().In(location).Format("2006-01-02")
	var usage model.StudentDailyArenaUsage
	err = tx.Where("student_id = ? AND day = ?", studentID, day).First(&usage).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return tx.Create(&model.StudentDailyArenaUsage{StudentID: studentID, Day: day, Starts: 1}).Error
	}
	if err != nil {
		return err
	}
	if usage.Starts >= MaxDailyStudentStarts {
		return ErrDailyStartLimit
	}
	return tx.Model(&usage).Update("starts", usage.Starts+1).Error
}

// Safe fallbacks are applied when an older challenge revision leaves a
// resource limit unset. Explicit revision values are still restricted to the
// small provider allow-list in resolveAllowedLimit.
const (
	fallbackCPUDeciCores = 1
	fallbackMemoryMB     = 128
)

func specFor(instanceID string, revision model.ChallengeRevision, flag string) arena.InstanceSpec {
	policy := deploymentplan.Normalize(deploymentplan.Suggestion{Difficulty: revision.Difficulty})
	spec := arena.InstanceSpec{
		ID: instanceID, Image: revision.Image, ImageDigest: revision.ImageDigest,
		ExposedPort:  revision.ExposePort,
		CPUDeciCores: resolveAllowedLimit(revision.CPUDeciCores, fallbackCPUDeciCores, []int{1, 2, 5}),
		MemoryMB:     resolveAllowedLimit(revision.MemoryMB, fallbackMemoryMB, []int{128, 256, 512}),
		StorageMB:    revision.StorageMB, NetworkMode: revision.NetworkMode, Lifetime: time.Duration(policy.RuntimeDurationMinutes) * time.Minute,
		Labels:          map[string]string{"lure.revision": revision.ID},
		RuntimeTemplate: normalizedRevisionRuntime(revision.RuntimeTemplate),
	}
	if flag != "" {
		spec.Environment = map[string]string{"LURE_FLAG": flag}
	}
	return spec
}

func lifetimeForDifficulty(difficulty string) time.Duration {
	policy := deploymentplan.Normalize(deploymentplan.Suggestion{Difficulty: difficulty})
	return time.Duration(policy.RuntimeDurationMinutes) * time.Minute
}

func (service *Service) runtimeAsset(db *gorm.DB, revisionID string) (model.ChallengeRuntimeAsset, error) {
	var asset model.ChallengeRuntimeAsset
	err := db.Select("file_name", "content", "access_mode").First(&asset, "revision_id = ?", revisionID).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return model.ChallengeRuntimeAsset{}, nil
	}
	return asset, err
}

func attachRuntimeAsset(db *gorm.DB, spec *arena.InstanceSpec, revision model.ChallengeRevision, asset model.ChallengeRuntimeAsset, flag string) error {
	if db == nil || spec == nil {
		return ErrConflict
	}
	runtimeTemplate := normalizedRevisionRuntime(revision.RuntimeTemplate)
	spec.RuntimeTemplate = runtimeTemplate
	if revision.Type != model.ChallengeTypeDynamicContainer {
		return nil
	}
	if runtimeTemplate == deploymentplan.RuntimeCustomImage {
		// Teacher-supplied images contain their own application and startup
		// contract. The platform injects only LURE_FLAG and the audited Pod
		// policy; no ConfigMap asset is mounted.
		return nil
	}
	if runtimeTemplate != deploymentplan.RuntimeFileDownload && strings.TrimSpace(asset.Content) == "" {
		return ErrConflict
	}
	spec.AssetFileName = asset.FileName
	switch runtimeTemplate {
	case deploymentplan.RuntimeBasicWeb:
		normalized, _, err := challengeruntime.Normalize(asset.Content)
		if err != nil {
			return ErrConflict
		}
		spec.AssetFileName = challengeruntime.FileName
		spec.AssetContent = normalized
	case deploymentplan.RuntimeStaticHTML:
		spec.AssetContent = renderRuntimeHTML(asset.Content, flag)
		spec.StaticHTML = spec.AssetContent
	case deploymentplan.RuntimeFileDownload:
		var attachment model.ChallengeAttachment
		if err := db.First(&attachment, "revision_id = ?", revision.ID).Error; err != nil {
			return ErrConflict
		}
		if attachment.VerificationHash != "" && len(attachment.VerificationHash) != 64 {
			return ErrConflict
		}
		task := "下载附件并完成分析，找到最终 Flag 后回到题目页提交。"
		hint := "请先保存原始文件，再使用合适的本地工具检查。"
		if attachment.VerificationHash != "" {
			task = "下载附件并完成分析，恢复验证口令。"
			hint = "请先保存原始文件；恢复口令后在本页验证并获取 Flag。"
		}
		manifest := fileDownloadManifest{Title: revision.Title, Description: revision.Description, Task: task, Hint: hint, FileName: attachment.FileName, SizeLabel: formatAttachmentSize(attachment.SizeBytes), VerificationHash: attachment.VerificationHash}
		encoded, err := json.Marshal(manifest)
		if err != nil {
			return ErrConflict
		}
		spec.AssetFileName = "manifest.json"
		spec.AssetContent = string(encoded)
	default:
		return ErrConflict
	}
	return nil
}

func formatAttachmentSize(size int64) string {
	if size < 1024*1024 {
		return fmt.Sprintf("%.1f KB", float64(size)/1024)
	}
	return fmt.Sprintf("%.1f MB", float64(size)/(1024*1024))
}

func normalizedRevisionRuntime(value string) string {
	if value == deploymentplan.RuntimeBasicWeb {
		return deploymentplan.RuntimeBasicWeb
	}
	if value == deploymentplan.RuntimeStaticHTML {
		return deploymentplan.RuntimeStaticHTML
	}
	if value == deploymentplan.RuntimeFileDownload {
		return deploymentplan.RuntimeFileDownload
	}
	if value == deploymentplan.RuntimeCustomImage {
		return deploymentplan.RuntimeCustomImage
	}
	return ""
}

// renderRuntimeHTML adds the per-student completion Flag to a teacher-reviewed
// page only at launch time. The plaintext remains in the ephemeral ConfigMap
// and is deleted with the instance; SQLite stores only its hash on progress.
func renderRuntimeHTML(content, flag string) string {
	content = strings.TrimSpace(content)
	flag = strings.TrimSpace(flag)
	if content == "" || flag == "" {
		return content
	}
	panel := `<aside id="lure-completion" style="position:fixed;right:16px;bottom:16px;z-index:2147483647;max-width:420px;padding:14px 16px;border:1px solid #bfd4ff;border-radius:12px;background:#f7faff;color:#183153;font:14px/1.55 system-ui,sans-serif;box-shadow:0 8px 30px rgba(20,55,110,.16)"><strong style="display:block;margin-bottom:5px">Lure 完成码</strong><span>完成页面任务后，将下面的 Flag 提交回题目页：</span><code style="display:block;margin-top:7px;overflow-wrap:anywhere;user-select:all">` + html.EscapeString(flag) + `</code></aside>`
	lower := strings.ToLower(content)
	if index := strings.LastIndex(lower, "</body>"); index >= 0 {
		return content[:index] + panel + content[index:]
	}
	return content + panel
}

// resolveAllowedLimit keeps provider input on the discrete CPU and memory
// units exposed by Sealos. Values from older revisions are rounded down to
// the nearest supported tier so a stale row can never request more capacity.
func resolveAllowedLimit(value, fallback int, allowed []int) int {
	if len(allowed) == 0 {
		return 0
	}
	if value <= 0 {
		value = fallback
	}
	selected := allowed[0]
	for _, candidate := range allowed {
		if value < candidate {
			break
		}
		selected = candidate
	}
	return selected
}

// trainingActive mirrors the training service's phase rules: a student may act
// only while the training is published, opened, and before its deadline.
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
