package ai

import (
	"context"
	"sort"
	"time"

	"lure.local/server/internal/model"
)

// ReviewEvidence is the single JSON document handed to the model as the only
// source of truth for a training review. It deliberately carries no flags,
// answer hashes, entry URLs, container credentials or other students' data —
// fields are whitelisted here rather than filtered later.
type ReviewEvidence struct {
	Challenge         ReviewChallenge    `json:"challenge"`
	Progress          ReviewProgress     `json:"progress"`
	Submissions       []ReviewSubmission `json:"submissions"`
	InstanceEvents    []InstanceEvent    `json:"instanceEvents"`
	HintsUsed         []string           `json:"hintsUsed"`
	AvailableEvidence []string           `json:"availableEvidence"`
	MissingEvidence   []string           `json:"missingEvidence"`
}

type ReviewChallenge struct {
	Category   string `json:"category"`
	Type       string `json:"type"`
	Difficulty string `json:"difficulty"`
}

type ReviewProgress struct {
	FirstTouchedAt  time.Time  `json:"firstTouchedAt"`
	SolvedAt        *time.Time `json:"solvedAt,omitempty"`
	DurationMinutes float64    `json:"durationMinutes"`
}

type ReviewSubmission struct {
	At     time.Time `json:"at"`
	Result string    `json:"result"`
}

type InstanceEvent struct {
	At    time.Time `json:"at"`
	Event string    `json:"event"`
}

// instanceAuditEvents maps audit actions onto the neutral event names shown
// to the model.
var instanceAuditEvents = map[string]string{
	"arena.instance_reserve":      "reserved",
	"arena.instance_renew":        "renewed",
	"arena.instance_destroy":      "destroyed",
	"arena.instance_auto_destroy": "auto_destroyed",
}

// buildReviewEvidence assembles the deterministic record bundle for one
// progress row. Authorization has already happened at request time.
func (service *Service) buildReviewEvidence(ctx context.Context, progressID string) (ReviewEvidence, error) {
	db := service.db.WithContext(ctx)

	var progress model.StudentChallengeProgress
	if err := db.First(&progress, "id = ?", progressID).Error; err != nil {
		return ReviewEvidence{}, notFoundOr(err)
	}
	var trainingChallenge model.TrainingChallenge
	if err := db.First(&trainingChallenge, "id = ?", progress.TrainingChallengeID).Error; err != nil {
		return ReviewEvidence{}, notFoundOr(err)
	}
	var revision model.ChallengeRevision
	if err := db.First(&revision, "id = ?", trainingChallenge.ChallengeRevisionID).Error; err != nil {
		return ReviewEvidence{}, notFoundOr(err)
	}

	evidence := ReviewEvidence{
		Challenge: ReviewChallenge{
			Category:   revision.Category,
			Type:       revision.Type,
			Difficulty: revision.Difficulty,
		},
		Progress: ReviewProgress{
			FirstTouchedAt: progress.CreatedAt,
			SolvedAt:       progress.SolvedAt,
		},
		Submissions:    []ReviewSubmission{},
		InstanceEvents: []InstanceEvent{},
		// Manual hints have no data model yet (cross-module dependency); the
		// empty list plus missingEvidence keeps the model from guessing.
		HintsUsed:         []string{},
		AvailableEvidence: []string{},
		MissingEvidence:   []string{"traffic", "terminal_ops", "writeup", "hints"},
	}
	if progress.SolvedAt != nil && progress.SolvedAt.After(progress.CreatedAt) {
		evidence.Progress.DurationMinutes = progress.SolvedAt.Sub(progress.CreatedAt).Minutes()
	}

	var submissions []model.Submission
	if err := db.Where("progress_id = ?", progress.ID).Order("created_at ASC").Find(&submissions).Error; err != nil {
		return ReviewEvidence{}, err
	}
	for _, submission := range submissions {
		evidence.Submissions = append(evidence.Submissions, ReviewSubmission{At: submission.CreatedAt, Result: submission.Result})
	}

	var instances []model.ArenaInstance
	if err := db.Where("progress_id = ?", progress.ID).Find(&instances).Error; err != nil {
		return ReviewEvidence{}, err
	}
	instanceIDs := make([]string, 0, len(instances))
	for _, instance := range instances {
		instanceIDs = append(instanceIDs, instance.ID)
		if instance.StartedAt != nil {
			evidence.InstanceEvents = append(evidence.InstanceEvents, InstanceEvent{At: *instance.StartedAt, Event: "started"})
		}
		if instance.Status == model.InstanceExpired {
			evidence.InstanceEvents = append(evidence.InstanceEvents, InstanceEvent{At: instance.UpdatedAt, Event: "expired"})
		}
		if instance.Status == model.InstanceFailed {
			evidence.InstanceEvents = append(evidence.InstanceEvents, InstanceEvent{At: instance.UpdatedAt, Event: "start_failed"})
		}
	}
	if len(instanceIDs) > 0 {
		var events []model.AuditLog
		if err := db.Where("target = ? AND target_id IN ?", "arena_instance", instanceIDs).
			Order("created_at ASC").Find(&events).Error; err != nil {
			return ReviewEvidence{}, err
		}
		for _, event := range events {
			name, ok := instanceAuditEvents[event.Action]
			if !ok {
				continue
			}
			evidence.InstanceEvents = append(evidence.InstanceEvents, InstanceEvent{At: event.CreatedAt, Event: name})
		}
	}
	sort.SliceStable(evidence.InstanceEvents, func(i, j int) bool {
		return evidence.InstanceEvents[i].At.Before(evidence.InstanceEvents[j].At)
	})

	if len(evidence.Submissions) > 0 {
		evidence.AvailableEvidence = append(evidence.AvailableEvidence, "submissions")
	}
	if len(evidence.InstanceEvents) > 0 {
		evidence.AvailableEvidence = append(evidence.AvailableEvidence, "instance_lifecycle")
	}
	return evidence, nil
}
