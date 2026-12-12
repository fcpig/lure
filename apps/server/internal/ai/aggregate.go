package ai

import (
	"context"
	"sort"

	"lure.local/server/internal/model"
)

// ClassAggregate is the desensitized bundle handed to the model for a class
// analysis. It carries aggregate numbers and anonymous distributions only —
// no usernames, user IDs, e-mails or per-student identifiable rows.
type ClassAggregate struct {
	MemberCount         int                  `json:"memberCount"`
	ChallengeCount      int                  `json:"challengeCount"`
	ExpectedCompletions int                  `json:"expectedCompletions"`
	SolvedCount         int                  `json:"solvedCount"`
	WrongSubmissions    int                  `json:"wrongSubmissions"`
	CompletionRate      float64              `json:"completionRate"`
	AverageSolveMinutes float64              `json:"averageSolveMinutes"`
	Challenges          []AggregateChallenge `json:"challenges"`
	SolvedPerStudent    []int                `json:"solvedPerStudent"`
}

type AggregateChallenge struct {
	Position         int     `json:"position"`
	Category         string  `json:"category"`
	Difficulty       string  `json:"difficulty"`
	AttemptedCount   int     `json:"attemptedCount"`
	SolvedCount      int     `json:"solvedCount"`
	WrongSubmissions int     `json:"wrongSubmissions"`
	CompletionRate   float64 `json:"completionRate"`
}

// buildClassAggregate computes the deterministic, training-scoped statistics
// for one class analysis. Numbers come from plain queries; the model only
// ever explains them.
func (service *Service) buildClassAggregate(ctx context.Context, trainingID string) (ClassAggregate, error) {
	db := service.db.WithContext(ctx)

	var training model.Training
	if err := db.First(&training, "id = ?", trainingID).Error; err != nil {
		return ClassAggregate{}, notFoundOr(err)
	}

	var memberIDs []string
	if err := db.Model(&model.ClassMembership{}).
		Where("class_id = ?", training.ClassID).Pluck("user_id", &memberIDs).Error; err != nil {
		return ClassAggregate{}, err
	}

	aggregate := ClassAggregate{
		MemberCount:      len(memberIDs),
		Challenges:       []AggregateChallenge{},
		SolvedPerStudent: []int{},
	}

	var links []model.TrainingChallenge
	if err := db.Where("training_id = ?", trainingID).Order("position ASC").Find(&links).Error; err != nil {
		return ClassAggregate{}, err
	}
	aggregate.ChallengeCount = len(links)
	aggregate.ExpectedCompletions = len(links) * len(memberIDs)
	if len(links) == 0 || len(memberIDs) == 0 {
		return aggregate, nil
	}

	linkIndex := make(map[string]int, len(links))
	linkIDs := make([]string, 0, len(links))
	revisionIDs := make([]string, 0, len(links))
	for _, link := range links {
		linkIndex[link.ID] = len(aggregate.Challenges)
		linkIDs = append(linkIDs, link.ID)
		revisionIDs = append(revisionIDs, link.ChallengeRevisionID)
		aggregate.Challenges = append(aggregate.Challenges, AggregateChallenge{Position: link.Position})
	}
	var revisions []model.ChallengeRevision
	if err := db.Where("id IN ?", revisionIDs).Find(&revisions).Error; err != nil {
		return ClassAggregate{}, err
	}
	revisionByID := make(map[string]model.ChallengeRevision, len(revisions))
	for _, revision := range revisions {
		revisionByID[revision.ID] = revision
	}
	for i, link := range links {
		if revision, ok := revisionByID[link.ChallengeRevisionID]; ok {
			aggregate.Challenges[i].Category = revision.Category
			aggregate.Challenges[i].Difficulty = revision.Difficulty
		}
	}

	var progresses []model.StudentChallengeProgress
	if err := db.Where("training_challenge_id IN ? AND student_id IN ?", linkIDs, memberIDs).
		Find(&progresses).Error; err != nil {
		return ClassAggregate{}, err
	}
	progressLink := make(map[string]string, len(progresses))
	progressIDs := make([]string, 0, len(progresses))
	solvedByStudent := make(map[string]int, len(memberIDs))
	var totalSolveMinutes float64
	var timedSolves int
	for _, progress := range progresses {
		index, ok := linkIndex[progress.TrainingChallengeID]
		if !ok {
			continue
		}
		progressIDs = append(progressIDs, progress.ID)
		progressLink[progress.ID] = progress.TrainingChallengeID
		aggregate.Challenges[index].AttemptedCount++
		if progress.SolvedAt == nil {
			continue
		}
		aggregate.SolvedCount++
		aggregate.Challenges[index].SolvedCount++
		solvedByStudent[progress.StudentID]++
		if progress.SolvedAt.After(progress.CreatedAt) {
			totalSolveMinutes += progress.SolvedAt.Sub(progress.CreatedAt).Minutes()
			timedSolves++
		}
	}
	if len(progressIDs) > 0 {
		type submissionRow struct{ ProgressID string }
		var submissions []submissionRow
		if err := db.Model(&model.Submission{}).
			Select("progress_id").Where("progress_id IN ? AND result = ?", progressIDs, model.SubmissionWrong).
			Scan(&submissions).Error; err != nil {
			return ClassAggregate{}, err
		}
		for _, submission := range submissions {
			trainingChallengeID, ok := progressLink[submission.ProgressID]
			if !ok {
				continue
			}
			index, ok := linkIndex[trainingChallengeID]
			if !ok {
				continue
			}
			aggregate.WrongSubmissions++
			aggregate.Challenges[index].WrongSubmissions++
		}
	}
	if aggregate.ExpectedCompletions > 0 {
		aggregate.CompletionRate = float64(aggregate.SolvedCount) / float64(aggregate.ExpectedCompletions)
	}
	if timedSolves > 0 {
		aggregate.AverageSolveMinutes = totalSolveMinutes / float64(timedSolves)
	}
	for i := range aggregate.Challenges {
		if aggregate.MemberCount > 0 {
			aggregate.Challenges[i].CompletionRate = float64(aggregate.Challenges[i].SolvedCount) / float64(aggregate.MemberCount)
		}
	}

	// Anonymous distributions: every class member contributes a data point,
	// including students who never touched the training.
	for _, memberID := range memberIDs {
		aggregate.SolvedPerStudent = append(aggregate.SolvedPerStudent, solvedByStudent[memberID])
	}
	sort.Sort(sort.Reverse(sort.IntSlice(aggregate.SolvedPerStudent)))
	return aggregate, nil
}
