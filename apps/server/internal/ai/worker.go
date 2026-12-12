package ai

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	"lure.local/server/internal/audit"
	"lure.local/server/internal/model"
)

// Failure reason categories persisted on failed reports and shown to users.
const (
	failureCallFailed    = "ai_call_failed"
	failureInvalidOutput = "invalid_output"
	failureBuildFailed   = "evidence_build_failed"
	failureInterrupted   = "worker_interrupted"
)

// Worker drains pending AI reports in the background, mirroring the arena
// reconciler pattern. Model calls always run outside database transactions.
type Worker struct {
	service         *Service
	factory         ClientFactory
	interval        time.Duration
	profileInterval time.Duration
	stuckLimit      time.Duration
	batch           int
}

func NewWorker(service *Service, factory ClientFactory) *Worker {
	return &Worker{service: service, factory: factory, interval: time.Minute, profileInterval: 30 * time.Minute, stuckLimit: 10 * time.Minute, batch: maxConcurrentGenerations}
}

// Run processes newly queued reports immediately. The minute-level scan is
// only crash recovery for work created before this process started.
func (worker *Worker) Run(ctx context.Context) {
	if err := worker.Sweep(ctx); err != nil {
		slog.Warn("initial ai report sweep failed", "error", err)
	}
	worker.maintainProfilesIfEnabled(ctx, false)
	ticker := time.NewTicker(worker.interval)
	defer ticker.Stop()
	profileTicker := time.NewTicker(worker.profileInterval)
	defer profileTicker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-worker.service.workerWakeups():
			if err := worker.Sweep(ctx); err != nil {
				slog.Warn("ai report wake-up failed", "error", err)
			}
			// A new learning plan is often requested immediately after a student
			// updates their goal. Refresh compact profiles on the same wake-up so
			// the plan does not wait for the periodic maintenance interval.
			worker.maintainProfilesIfEnabled(ctx, true)
		case <-ticker.C:
			if err := worker.Sweep(ctx); err != nil {
				slog.Warn("ai report sweep failed", "error", err)
			}
		case <-profileTicker.C:
			worker.maintainProfilesIfEnabled(ctx, false)
		}
	}
}

// Sweep performs one pass: recover reports orphaned in running state (e.g.
// after a crash), then process a small batch of pending reports. Exposed for
// tests.
func (worker *Worker) Sweep(ctx context.Context) error {
	service := worker.service
	cutoff := service.now().Add(-worker.stuckLimit)
	if err := service.db.WithContext(ctx).Model(&model.AIReport{}).
		Where("status = ? AND updated_at < ?", model.AIReportRunning, cutoff).
		Updates(map[string]any{"status": model.AIReportFailed, "failure_reason": failureInterrupted}).Error; err != nil {
		return err
	}

	settings, err := service.settings(ctx)
	if err != nil {
		return err
	}
	if !settings.Enabled {
		// A report can outlive a configuration change. Leaving it pending makes
		// clients poll forever, so convert it to a visible terminal state.
		if err := service.db.WithContext(ctx).Model(&model.AIReport{}).
			Where("status = ?", model.AIReportPending).
			Updates(map[string]any{"status": model.AIReportFailed, "failure_reason": "ai_disabled"}).Error; err != nil {
			return err
		}
		return nil
	}

	var pending []model.AIReport
	if err := service.db.WithContext(ctx).
		Where("status = ?", model.AIReportPending).
		Order("created_at ASC").Limit(worker.batch).Find(&pending).Error; err != nil {
		return err
	}
	var group sync.WaitGroup
	group.Add(len(pending))
	for _, report := range pending {
		report := report
		// Reports are independent once claimed. Processing this small batch in
		// parallel prevents a slow call from holding the next report, while the
		// service-wide generation limiter also covers interactive chat.
		go func() {
			defer group.Done()
			worker.process(ctx, settings, report)
		}()
	}
	group.Wait()
	return nil
}

func (worker *Worker) maintainProfilesIfEnabled(ctx context.Context, force bool) {
	settings, err := worker.service.settings(ctx)
	if err != nil || !settings.Enabled {
		return
	}
	if err := worker.maintainProfiles(ctx, settings, force); err != nil {
		slog.Warn("learning profile maintenance failed", "error", err)
	}
}

// process claims one pending report, generates its content and stores the
// terminal state. Any error path degrades to a failed report — never a
// blocked queue.
func (worker *Worker) process(ctx context.Context, settings Settings, report model.AIReport) {
	service := worker.service
	claim := service.db.WithContext(ctx).Model(&model.AIReport{}).
		Where("id = ? AND status = ?", report.ID, model.AIReportPending).
		Update("status", model.AIReportRunning)
	if claim.Error != nil || claim.RowsAffected == 0 {
		return
	}

	systemPrompt, promptVersion, err := promptFor(report.Kind)
	if err != nil {
		worker.fail(ctx, report, failureBuildFailed, err)
		return
	}
	inputJSON, err := worker.buildInput(ctx, report)
	if err != nil {
		worker.fail(ctx, report, failureBuildFailed, err)
		return
	}

	client, err := worker.factory(ctx, settings)
	if err != nil {
		worker.fail(ctx, report, failureCallFailed, err)
		return
	}

	request := GenerationRequest{
		Task: report.Kind, Model: settings.Model, SystemPrompt: systemPrompt,
		Prompt: userPayload(report.Kind, inputJSON),
	}
	if err := validateGenerationRequest(request); err != nil {
		worker.fail(ctx, report, failureBuildFailed, err)
		return
	}
	callCtx, cancel := context.WithTimeout(ctx, settings.Timeout())
	var response GenerationResponse
	callErr := service.withGenerationSlot(callCtx, func() error {
		var err error
		response, err = generateWithOneRetry(callCtx, client, request)
		return err
	})
	cancel()
	if callErr != nil {
		worker.fail(ctx, report, failureCallFailed, callErr)
		return
	}
	content, modelVersion := response.Content, response.ModelVersion
	if err := validateOutput(report.Kind, content); err != nil {
		worker.fail(ctx, report, failureInvalidOutput, err)
		return
	}
	if modelVersion == "" {
		modelVersion = settings.Model
	}
	if err := service.db.WithContext(ctx).Model(&model.AIReport{}).
		Where("id = ? AND status = ?", report.ID, model.AIReportRunning).
		Updates(map[string]any{
			"status":         model.AIReportCompleted,
			"content":        strings.TrimSpace(content),
			"model_version":  modelVersion,
			"prompt_version": promptVersion,
			"failure_reason": "",
		}).Error; err != nil {
		slog.Warn("store ai report", "reportId", report.ID, "error", err)
	}
}

func (worker *Worker) buildInput(ctx context.Context, report model.AIReport) ([]byte, error) {
	switch report.Kind {
	case model.AIReportKindTrainingReview:
		evidence, err := worker.service.buildReviewEvidence(ctx, report.SubjectID)
		if err != nil {
			return nil, err
		}
		return json.Marshal(evidence)
	case model.AIReportKindClassAnalysis:
		aggregate, err := worker.service.buildClassAggregate(ctx, report.SubjectID)
		if err != nil {
			return nil, err
		}
		return json.Marshal(aggregate)
	case model.AIReportKindLearningPlan:
		evidence, err := worker.service.buildLearningPlanEvidence(ctx, report.SubjectID)
		if err != nil {
			return nil, err
		}
		return json.Marshal(evidence)
	default:
		return nil, fmt.Errorf("unknown ai report kind %q", report.Kind)
	}
}

// fail stores the failure category and audits it. Error details go to the
// log only — they may contain upstream messages unfit for end users.
func (worker *Worker) fail(ctx context.Context, report model.AIReport, reason string, cause error) {
	slog.Warn("ai report failed", "reportId", report.ID, "kind", report.Kind, "reason", reason, "error", cause)
	if err := worker.service.db.WithContext(ctx).Model(&model.AIReport{}).
		Where("id = ?", report.ID).
		Updates(map[string]any{"status": model.AIReportFailed, "failure_reason": reason}).Error; err != nil {
		slog.Warn("store ai report failure", "reportId", report.ID, "error", err)
		return
	}
	if err := audit.Record(ctx, worker.service.db.WithContext(ctx), nil, "ai.report_failed", "ai_report", report.ID, reason); err != nil {
		slog.Warn("audit ai report failure", "reportId", report.ID, "error", err)
	}
}
