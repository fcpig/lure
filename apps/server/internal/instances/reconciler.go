package instances

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"lure.local/server/internal/arena"
	"lure.local/server/internal/model"
)

// Reconciler reaps expired and stuck instances from durable database rows.
// It deliberately never scans and deletes resources unknown to this database.
type Reconciler struct {
	service      *Service
	interval     time.Duration
	pendingLimit time.Duration
}

func NewReconciler(service *Service) *Reconciler {
	// Three minutes keeps cleanup prompt enough for abandoned or failed
	// challenges while avoiding unnecessary steady Kubernetes API polling.
	return &Reconciler{service: service, interval: 3 * time.Minute, pendingLimit: 2 * time.Minute}
}

// Run blocks until ctx is cancelled, sweeping once immediately and then on
// each tick.
func (reconciler *Reconciler) Run(ctx context.Context) error {
	if err := reconciler.Sweep(ctx); err != nil {
		slog.Warn("arena initial reconcile failed", "error", err)
	}
	ticker := time.NewTicker(reconciler.interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-reconciler.service.cleanupWake:
			if err := reconciler.cleanupPending(ctx, true); err != nil {
				slog.Warn("arena queued cleanup failed", "error", err)
			}
		case <-ticker.C:
			if err := reconciler.Sweep(ctx); err != nil {
				slog.Warn("arena reconcile failed", "error", err)
			}
		}
	}
}

// Sweep performs one reconciliation pass. Exposed for tests with an injected clock.
func (reconciler *Reconciler) Sweep(ctx context.Context) error {
	now := reconciler.service.now().UTC()
	service := reconciler.service

	var expired []model.ArenaInstance
	if err := service.db.WithContext(ctx).
		Where("status = ? AND expires_at IS NOT NULL AND expires_at < ?", model.InstanceRunning, now).
		Find(&expired).Error; err != nil {
		return err
	}
	for _, instance := range expired {
		// Claim the row before touching the container. A renew may have
		// pushed expires_at into the future between the query above and
		// now; repeating the predicate in the update means the renewed
		// instance matches zero rows and keeps running instead of having
		// its container torn down under a student who just extended it.
		claim := service.db.WithContext(ctx).Model(&model.ArenaInstance{}).
			Where("id = ? AND status = ? AND expires_at IS NOT NULL AND expires_at < ?",
				instance.ID, model.InstanceRunning, now).
			Updates(map[string]any{"status": model.InstanceDeleting, "cleanup_reason": "expired", "failure_code": "", "failure_reason": ""})
		if claim.Error != nil {
			slog.Warn("claim expired instance", "instanceId", instance.ID, "error", claim.Error)
			continue
		}
		if claim.RowsAffected == 0 {
			continue
		}
		providerRef := ""
		if instance.ProviderRef != nil {
			providerRef = *instance.ProviderRef
		}
		if err := service.finishCleanup(ctx, instance.ID, providerRef); err != nil {
			slog.Warn("delete expired arena instance", "instanceId", instance.ID, "error", err)
		}
	}

	// Retry deletions that failed because Sealos/Kubernetes was temporarily
	// unavailable. This is what makes the configured expiry a durable cleanup
	// instruction rather than a best-effort one-shot timer.
	if err := reconciler.cleanupPending(ctx, false); err != nil {
		return err
	}

	// A running instance whose Pod was removed or entered a terminal state
	// outside Lure (node eviction, an external deletion) must not wait
	// for expiry: the student would face a dead environment. The same
	// claim-before-delete ordering as expiry guards against a concurrent
	// renew or destroy.
	var running []model.ArenaInstance
	if err := service.db.WithContext(ctx).
		Where("status = ?", model.InstanceRunning).
		Find(&running).Error; err != nil {
		return err
	}
	for _, instance := range running {
		if instance.ProviderRef == nil {
			continue
		}
		handle, inspectErr := service.provider.Inspect(ctx, *instance.ProviderRef)
		if inspectErr == nil && handle.Status != "failed" && handle.Status != "succeeded" {
			continue
		}
		if inspectErr != nil && !errors.Is(inspectErr, arena.ErrNotFound) {
			// A transient provider failure leaves the judgement to the next sweep.
			continue
		}
		reason := "runtime container is no longer available"
		if inspectErr == nil {
			reason = "runtime container entered terminal state: " + handle.Status
		}
		claim := service.db.WithContext(ctx).Model(&model.ArenaInstance{}).
			Where("id = ? AND status = ?", instance.ID, model.InstanceRunning).
			Updates(map[string]any{"status": model.InstanceDeleting, "cleanup_reason": "runtime_lost", "failure_code": FailureRuntimeLost, "failure_reason": reason})
		if claim.Error != nil {
			slog.Warn("claim instance with lost container", "instanceId", instance.ID, "error", claim.Error)
			continue
		}
		if claim.RowsAffected == 0 {
			continue
		}
		if err := service.finishCleanup(ctx, instance.ID, *instance.ProviderRef); err != nil {
			slog.Warn("delete arena instance with lost container", "instanceId", instance.ID, "error", err)
		}
	}

	// Instances stuck in pending past the limit never finalized (crash, timeout).
	// Their provider reference was persisted with the reservation, so cleanup is
	// exact and does not require a namespace-wide orphan scan.
	pendingCutoff := now.Add(-reconciler.pendingLimit)
	var pending []model.ArenaInstance
	if err := service.db.WithContext(ctx).
		Where("status = ? AND created_at < ?", model.InstancePending, pendingCutoff).
		Find(&pending).Error; err != nil {
		return err
	}
	for _, instance := range pending {
		claim := service.db.WithContext(ctx).Model(&model.ArenaInstance{}).
			Where("id = ? AND status = ? AND created_at < ?", instance.ID, model.InstancePending, pendingCutoff).
			Updates(map[string]any{"status": model.InstanceDeleting, "cleanup_reason": "reservation_timeout", "failure_code": FailureReservationTimeout, "failure_reason": "reservation timed out"})
		if claim.Error != nil {
			slog.Warn("claim timed-out arena reservation", "instanceId", instance.ID, "error", claim.Error)
			continue
		}
		if claim.RowsAffected == 0 {
			continue
		}
		providerRef := service.provider.ReferenceForInstance(instance.ID)
		if instance.ProviderRef != nil && *instance.ProviderRef != "" {
			providerRef = *instance.ProviderRef
		}
		if err := service.finishCleanup(ctx, instance.ID, providerRef); err != nil {
			slog.Warn("clean timed-out arena reservation", "instanceId", instance.ID, "error", err)
		}
	}
	return nil
}

func (reconciler *Reconciler) cleanupPending(ctx context.Context, solvedOnly bool) error {
	service := reconciler.service
	var pending []model.ArenaInstance
	query := service.db.WithContext(ctx).Where("status IN ?", []string{model.InstanceDeleting, model.InstanceCleanupFailed})
	if solvedOnly {
		query = query.Where("cleanup_reason = ?", "solved")
	}
	if err := query.Find(&pending).Error; err != nil {
		return err
	}
	for _, instance := range pending {
		if err := ctx.Err(); err != nil {
			return err
		}
		providerRef := ""
		if instance.ProviderRef != nil {
			providerRef = *instance.ProviderRef
		}
		if err := service.finishCleanup(ctx, instance.ID, providerRef); err != nil {
			slog.Warn("delete queued arena instance", "instanceId", instance.ID, "error", err)
		}
	}
	return nil
}
