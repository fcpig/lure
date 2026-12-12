package submission_test

import (
	"context"
	"sync"
	"testing"
	"time"

	"lure.local/server/internal/database"
	"lure.local/server/internal/deploymentplan"
	"lure.local/server/internal/flags"
	"lure.local/server/internal/model"
	"lure.local/server/internal/submission"
)

type instanceDestroySpy struct{ instanceID string }

func (spy *instanceDestroySpy) DestroyForProgress(context.Context, string) error { return nil }
func (spy *instanceDestroySpy) DestroyForInstance(_ context.Context, id string) error {
	spy.instanceID = id
	return nil
}

func TestSubmit_Concurrency(t *testing.T) {
	store := database.NewTestStore(t)
	service := submission.NewService(store.ORM)

	teacher := database.MustCreateUser(t, store.ORM, "teacher", model.RoleTeacher)
	student := database.MustCreateUser(t, store.ORM, "student", model.RoleStudent)
	class := database.MustCreateClass(t, store.ORM, teacher.ID, "CTF101", "")
	database.MustAddClassMember(t, store.ORM, class.ID, student.ID)

	challenge := database.MustCreateChallenge(t, store.ORM, teacher.ID, "Flag Race", "web")
	revision := database.MustCreateRevision(t, store.ORM, challenge.ID, teacher.ID, "flag{test}", model.ChallengeTypeStaticAttachment)
	now := time.Now().Add(-time.Hour)
	deadline := time.Now().Add(time.Hour)
	training := database.MustCreateTraining(t, store.ORM, teacher.ID, class.ID, "Week1", &now, &deadline, model.TrainingPublished)
	tc := database.MustAddTrainingChallenge(t, store.ORM, training.ID, revision.ID, 100, 1)

	// Two goroutines submit the correct flag concurrently.
	const workers = 2
	var wg sync.WaitGroup
	results := make([]submission.Result, workers)
	wg.Add(workers)
	for i := 0; i < workers; i++ {
		go func(idx int) {
			defer wg.Done()
			result, err := service.Submit(context.Background(), student, tc.ID, "flag{test}")
			if err != nil {
				t.Errorf("worker %d: unexpected error: %v", idx, err)
				return
			}
			results[idx] = result
		}(i)
	}
	wg.Wait()

	// Exactly one correct, one duplicate.
	correctCount, duplicateCount := 0, 0
	for _, r := range results {
		switch r.Result {
		case model.SubmissionCorrect:
			correctCount++
		case model.SubmissionDuplicate:
			duplicateCount++
		default:
			t.Errorf("unexpected result: %s", r.Result)
		}
	}
	if correctCount != 1 || duplicateCount != 1 {
		t.Errorf("expected 1 correct and 1 duplicate, got %d correct and %d duplicate", correctCount, duplicateCount)
	}

	var progress model.StudentChallengeProgress
	if err := store.ORM.First(&progress, "student_id = ? AND training_challenge_id = ?", student.ID, tc.ID).Error; err != nil {
		t.Fatalf("failed to load progress: %v", err)
	}
	if progress.Status != model.ProgressSolved { t.Errorf("status = %s, want solved", progress.Status) }
}

func TestSubmit_ArchivedClassRejected(t *testing.T) {
	store := database.NewTestStore(t)
	service := submission.NewService(store.ORM)

	teacher := database.MustCreateUser(t, store.ORM, "archive_teacher", model.RoleTeacher)
	student := database.MustCreateUser(t, store.ORM, "archive_student", model.RoleStudent)
	class := database.MustCreateClass(t, store.ORM, teacher.ID, "Archived", "")
	database.MustAddClassMember(t, store.ORM, class.ID, student.ID)
	challenge := database.MustCreateChallenge(t, store.ORM, teacher.ID, "Archived challenge", "web")
	revision := database.MustCreateRevision(t, store.ORM, challenge.ID, teacher.ID, "flag{archive}", model.ChallengeTypeStaticAttachment)
	openedAt, deadline := time.Now().Add(-time.Hour), time.Now().Add(time.Hour)
	training := database.MustCreateTraining(t, store.ORM, teacher.ID, class.ID, "Week 1", &openedAt, &deadline, model.TrainingPublished)
	trainingChallenge := database.MustAddTrainingChallenge(t, store.ORM, training.ID, revision.ID, 100, 1)
	if err := store.ORM.Model(&class).Update("archived", true).Error; err != nil {
		t.Fatalf("archive class: %v", err)
	}

	if _, err := service.Submit(context.Background(), student, trainingChallenge.ID, "flag{archive}"); err != submission.ErrConflict {
		t.Fatalf("submit to archived class error = %v, want ErrConflict", err)
	}
}

func TestDatabaseRejectsMultiFlagRevision(t *testing.T) {
	store := database.NewTestStore(t)
	teacher := database.MustCreateUser(t, store.ORM, "multi_teacher", model.RoleTeacher)
	challenge := database.MustCreateChallenge(t, store.ORM, teacher.ID, "Stages", "web")
	revision := database.MustCreateRevision(t, store.ORM, challenge.ID, teacher.ID, "", model.ChallengeTypeStaticContainer)
	final := model.ChallengeFlag{RevisionID: revision.ID, Code: "flag", Name: "最终 Flag", Description: "完成题目", AnswerHash: flags.Hash("flag{final}"), Position: 1, Final: true}
	if err := store.ORM.Create(&final).Error; err != nil {
		t.Fatal(err)
	}
	extra := model.ChallengeFlag{RevisionID: revision.ID, Code: "extra", Name: "额外 Flag", Description: "不应允许", AnswerHash: flags.Hash("flag{extra}"), Position: 2}
	if err := store.ORM.Create(&extra).Error; err == nil {
		t.Fatal("database accepted a second Flag for one revision")
	}
}

func TestPractice_TeacherCanJudgeBuiltInWithoutCreatingLearningData(t *testing.T) {
	store := database.NewTestStore(t)
	service := submission.NewService(store.ORM)
	teacher := database.MustCreateUser(t, store.ORM, "practice_teacher", model.RoleTeacher)
	challenge := model.Challenge{OwnerID: teacher.ID, Code: "builtin", SystemOwned: true}
	if err := store.ORM.Create(&challenge).Error; err != nil {
		t.Fatal(err)
	}
	revision := database.MustCreateRevision(t, store.ORM, challenge.ID, teacher.ID, "", model.ChallengeTypeURL)
	final := model.ChallengeFlag{RevisionID: revision.ID, Code: "flag", Name: "最终 Flag", AnswerHash: flags.Hash("flag{final}"), Position: 1, Final: true}
	if err := store.ORM.Create(&final).Error; err != nil {
		t.Fatal(err)
	}
	if err := store.ORM.Model(&challenge).Update("current_revision_id", revision.ID).Error; err != nil {
		t.Fatal(err)
	}

	result, err := service.Practice(context.Background(), teacher, revision.ID, "flag{final}")
	if err != nil || result.Result != model.SubmissionCorrect || !result.ChallengeSolved {
		t.Fatalf("practice = %#v, err = %v", result, err)
	}
	var progressCount, submissionCount int64
	store.ORM.Model(&model.StudentChallengeProgress{}).Count(&progressCount)
	store.ORM.Model(&model.Submission{}).Count(&submissionCount)
	if progressCount != 0 || submissionCount != 0 {
		t.Fatalf("free practice polluted learning data: progress=%d submissions=%d", progressCount, submissionCount)
	}
}

func TestPracticeInstance_JudgesStandaloneFlagWithoutLearningData(t *testing.T) {
	store := database.NewTestStore(t)
	service := submission.NewService(store.ORM)
	destroyer := &instanceDestroySpy{}
	service.SetInstanceDestroyer(destroyer)
	teacher := database.MustCreateUser(t, store.ORM, "standalone_teacher", model.RoleTeacher)
	student := database.MustCreateUser(t, store.ORM, "standalone_student", model.RoleStudent)
	challenge := model.Challenge{OwnerID: teacher.ID, SystemOwned: false}
	if err := store.ORM.Create(&challenge).Error; err != nil {
		t.Fatal(err)
	}
	revision := database.MustCreateRevision(t, store.ORM, challenge.ID, teacher.ID, "", model.ChallengeTypeDynamicContainer)
	if err := store.ORM.Model(&challenge).Update("current_revision_id", revision.ID).Error; err != nil {
		t.Fatal(err)
	}
	instance := model.ArenaInstance{
		OwnerID: student.ID, ChallengeRevisionID: revision.ID, Provider: "memory", Status: model.InstanceRunning,
		DynamicFlagHash: flags.Hash("flag{standalone}"),
	}
	if err := store.ORM.Create(&instance).Error; err != nil {
		t.Fatal(err)
	}
	wrong, err := service.PracticeInstance(context.Background(), student, instance.ID, "flag{wrong}")
	if err != nil || wrong.Result != model.SubmissionWrong {
		t.Fatalf("wrong practice = %#v, err=%v", wrong, err)
	}
	correct, err := service.PracticeInstance(context.Background(), student, instance.ID, "flag{standalone}")
	if err != nil || correct.Result != model.SubmissionCorrect || !correct.ChallengeSolved {
		t.Fatalf("correct practice = %#v, err=%v", correct, err)
	}
	if destroyer.instanceID != instance.ID {
		t.Fatalf("destroyed instance = %q, want %q", destroyer.instanceID, instance.ID)
	}
	var progressCount, submissionCount int64
	store.ORM.Model(&model.StudentChallengeProgress{}).Count(&progressCount)
	store.ORM.Model(&model.Submission{}).Count(&submissionCount)
	if progressCount != 0 || submissionCount != 0 {
		t.Fatalf("standalone practice polluted learning data: progress=%d submissions=%d", progressCount, submissionCount)
	}
}

func TestPracticeInstance_TeacherTestDoesNotCreateLearningData(t *testing.T) {
	store := database.NewTestStore(t)
	service := submission.NewService(store.ORM)
	teacher := database.MustCreateUser(t, store.ORM, "test_teacher", model.RoleTeacher)
	challenge := model.Challenge{OwnerID: teacher.ID, SystemOwned: false}
	if err := store.ORM.Create(&challenge).Error; err != nil {
		t.Fatal(err)
	}
	revision := database.MustCreateRevision(t, store.ORM, challenge.ID, teacher.ID, "", model.ChallengeTypeDynamicContainer)
	if err := store.ORM.Model(&challenge).Update("current_revision_id", revision.ID).Error; err != nil {
		t.Fatal(err)
	}
	instance := model.ArenaInstance{
		OwnerID: teacher.ID, ChallengeRevisionID: revision.ID, Provider: "memory", Status: model.InstanceRunning,
		DynamicFlagHash: flags.Hash("flag{teacher-test}"),
	}
	if err := store.ORM.Create(&instance).Error; err != nil {
		t.Fatal(err)
	}

	result, err := service.PracticeInstance(context.Background(), teacher, instance.ID, "flag{teacher-test}")
	if err != nil || result.Result != model.SubmissionCorrect || !result.ChallengeSolved {
		t.Fatalf("teacher test = %#v, err=%v", result, err)
	}
	var progressCount, submissionCount int64
	store.ORM.Model(&model.StudentChallengeProgress{}).Count(&progressCount)
	store.ORM.Model(&model.Submission{}).Count(&submissionCount)
	if progressCount != 0 || submissionCount != 0 {
		t.Fatalf("teacher test polluted learning data: progress=%d submissions=%d", progressCount, submissionCount)
	}
}

func TestPracticeInstance_FileDownloadUsesAttachmentFlag(t *testing.T) {
	store := database.NewTestStore(t)
	service := submission.NewService(store.ORM)
	destroyer := &instanceDestroySpy{}
	service.SetInstanceDestroyer(destroyer)
	teacher := database.MustCreateUser(t, store.ORM, "attachment_teacher", model.RoleTeacher)
	student := database.MustCreateUser(t, store.ORM, "attachment_student", model.RoleStudent)
	challenge := model.Challenge{OwnerID: teacher.ID, Visibility: model.ChallengeVisibilityPublic}
	if err := store.ORM.Create(&challenge).Error; err != nil {
		t.Fatal(err)
	}
	revision := database.MustCreateRevision(t, store.ORM, challenge.ID, teacher.ID, "", model.ChallengeTypeDynamicContainer)
	if err := store.ORM.Model(&revision).Updates(map[string]any{"runtime_template": deploymentplan.RuntimeFileDownload}).Error; err != nil {
		t.Fatal(err)
	}
	if err := store.ORM.Model(&challenge).Update("current_revision_id", revision.ID).Error; err != nil {
		t.Fatal(err)
	}
	target := model.ChallengeFlag{RevisionID: revision.ID, Code: "flag", Name: "最终 Flag", AnswerHash: flags.Hash("flag{from-attachment}"), Position: 1, Final: true}
	if err := store.ORM.Create(&target).Error; err != nil {
		t.Fatal(err)
	}
	instance := model.ArenaInstance{
		OwnerID: student.ID, ChallengeRevisionID: revision.ID, Provider: "memory", Status: model.InstanceRunning,
		DynamicFlagHash: flags.Hash("flag{ephemeral-unused}"),
	}
	if err := store.ORM.Create(&instance).Error; err != nil {
		t.Fatal(err)
	}

	result, err := service.PracticeInstance(context.Background(), student, instance.ID, "flag{from-attachment}")
	if err != nil || result.Result != model.SubmissionCorrect || !result.ChallengeSolved {
		t.Fatalf("attachment practice = %#v, err=%v", result, err)
	}
	if destroyer.instanceID != instance.ID {
		t.Fatalf("destroyed instance = %q, want %q", destroyer.instanceID, instance.ID)
	}
}

func TestSubmit_RateLimit(t *testing.T) {
	store := database.NewTestStore(t)
	service := submission.NewService(store.ORM)

	teacher := database.MustCreateUser(t, store.ORM, "teacher", model.RoleTeacher)
	student := database.MustCreateUser(t, store.ORM, "student", model.RoleStudent)
	class := database.MustCreateClass(t, store.ORM, teacher.ID, "CTF101", "")
	database.MustAddClassMember(t, store.ORM, class.ID, student.ID)

	challenge := database.MustCreateChallenge(t, store.ORM, teacher.ID, "Brute Force", "web")
	revision := database.MustCreateRevision(t, store.ORM, challenge.ID, teacher.ID, "flag{secret}", model.ChallengeTypeStaticAttachment)
	now := time.Now().Add(-time.Hour)
	deadline := time.Now().Add(time.Hour)
	training := database.MustCreateTraining(t, store.ORM, teacher.ID, class.ID, "Week1", &now, &deadline, model.TrainingPublished)
	tc := database.MustAddTrainingChallenge(t, store.ORM, training.ID, revision.ID, 100, 1)

	// Submit 5 wrong attempts within the rate window (all succeed).
	for i := 0; i < 5; i++ {
		result, err := service.Submit(context.Background(), student, tc.ID, "flag{wrong}")
		if err != nil {
			t.Fatalf("attempt %d: unexpected error: %v", i, err)
		}
		if result.Result != model.SubmissionWrong {
			t.Errorf("attempt %d: result = %s, want wrong", i, result.Result)
		}
	}

	// 6th attempt within the window should be rate-limited.
	result, err := service.Submit(context.Background(), student, tc.ID, "flag{wrong}")
	if err != nil {
		t.Fatalf("rate-limited attempt: unexpected error: %v", err)
	}
	if result.Result != model.SubmissionRateLimited {
		t.Errorf("result = %s, want rate_limited", result.Result)
	}
}

// TestSubmit_RateLimitedRetriesDoNotExtendWindow pins that only wrong answers
// feed the sliding window. Counting the rate_limited rows the limiter itself
// writes let a retrying client refresh its own lockout indefinitely.
func TestSubmit_RateLimitedRetriesDoNotExtendWindow(t *testing.T) {
	store := database.NewTestStore(t)
	service := submission.NewService(store.ORM)

	teacher := database.MustCreateUser(t, store.ORM, "teacher", model.RoleTeacher)
	student := database.MustCreateUser(t, store.ORM, "student", model.RoleStudent)
	class := database.MustCreateClass(t, store.ORM, teacher.ID, "CTF101", "")
	database.MustAddClassMember(t, store.ORM, class.ID, student.ID)

	challenge := database.MustCreateChallenge(t, store.ORM, teacher.ID, "Window", "web")
	revision := database.MustCreateRevision(t, store.ORM, challenge.ID, teacher.ID, "flag{secret}", model.ChallengeTypeStaticAttachment)
	openAt := time.Now().Add(-time.Hour)
	deadline := time.Now().Add(time.Hour)
	training := database.MustCreateTraining(t, store.ORM, teacher.ID, class.ID, "Week1", &openAt, &deadline, model.TrainingPublished)
	tc := database.MustAddTrainingChallenge(t, store.ORM, training.ID, revision.ID, 100, 1)

	for i := 0; i < 5; i++ {
		if _, err := service.Submit(context.Background(), student, tc.ID, "flag{wrong}"); err != nil {
			t.Fatalf("wrong attempt %d: %v", i, err)
		}
	}
	// Pile on retries while locked out.
	for i := 0; i < 5; i++ {
		result, err := service.Submit(context.Background(), student, tc.ID, "flag{wrong}")
		if err != nil {
			t.Fatalf("retry %d: %v", i, err)
		}
		if result.Result != model.SubmissionRateLimited {
			t.Fatalf("retry %d: result = %s, want rate_limited", i, result.Result)
		}
	}

	// Age out only the five wrong answers. If the rate_limited rows counted,
	// the student would still be locked out here.
	var progress model.StudentChallengeProgress
	if err := store.ORM.First(&progress, "student_id = ? AND training_challenge_id = ?", student.ID, tc.ID).Error; err != nil {
		t.Fatalf("load progress: %v", err)
	}
	stale := time.Now().Add(-2 * time.Minute)
	if err := store.ORM.Model(&model.Submission{}).
		Where("progress_id = ? AND result = ?", progress.ID, model.SubmissionWrong).
		Update("created_at", stale).Error; err != nil {
		t.Fatalf("age wrong submissions: %v", err)
	}

	result, err := service.Submit(context.Background(), student, tc.ID, "flag{secret}")
	if err != nil {
		t.Fatalf("submit after window: %v", err)
	}
	if result.Result != model.SubmissionCorrect {
		t.Fatalf("result = %s, want correct: rate_limited rows must not extend the window", result.Result)
	}
}

func TestSubmit_DynamicFlag(t *testing.T) {
	store := database.NewTestStore(t)
	service := submission.NewService(store.ORM)

	teacher := database.MustCreateUser(t, store.ORM, "teacher", model.RoleTeacher)
	student := database.MustCreateUser(t, store.ORM, "student", model.RoleStudent)
	class := database.MustCreateClass(t, store.ORM, teacher.ID, "CTF101", "")
	database.MustAddClassMember(t, store.ORM, class.ID, student.ID)

	challenge := database.MustCreateChallenge(t, store.ORM, teacher.ID, "Dynamic", "pwn")
	revision := database.MustCreateRevision(t, store.ORM, challenge.ID, teacher.ID, "", model.ChallengeTypeDynamicContainer)
	now := time.Now().Add(-time.Hour)
	deadline := time.Now().Add(time.Hour)
	training := database.MustCreateTraining(t, store.ORM, teacher.ID, class.ID, "Week1", &now, &deadline, model.TrainingPublished)
	tc := database.MustAddTrainingChallenge(t, store.ORM, training.ID, revision.ID, 100, 1)

	// Create progress with a dynamic flag (simulating an instance creation).
	dynamicFlag := "flag{unique_per_student}"
	progress := model.StudentChallengeProgress{
		StudentID:           student.ID,
		TrainingChallengeID: tc.ID,
		Status:              model.ProgressPending,
		DynamicFlagHash:     flags.Hash(dynamicFlag),
	}
	if err := store.ORM.Create(&progress).Error; err != nil {
		t.Fatalf("failed to create progress: %v", err)
	}

	// Submit the correct dynamic flag.
	result, err := service.Submit(context.Background(), student, tc.ID, dynamicFlag)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if result.Result != model.SubmissionCorrect {
		t.Errorf("result = %s, want correct", result.Result)
	}

	// Verify completion state updated.
	if err := store.ORM.First(&progress, "id = ?", progress.ID).Error; err != nil {
		t.Fatalf("failed to reload progress: %v", err)
	}
	if progress.Status != model.ProgressSolved { t.Errorf("status = %s, want solved", progress.Status) }
}

func TestSubmit_Authorization(t *testing.T) {
	store := database.NewTestStore(t)
	service := submission.NewService(store.ORM)

	teacher := database.MustCreateUser(t, store.ORM, "teacher", model.RoleTeacher)
	student := database.MustCreateUser(t, store.ORM, "student", model.RoleStudent)
	outsider := database.MustCreateUser(t, store.ORM, "outsider", model.RoleStudent)
	class := database.MustCreateClass(t, store.ORM, teacher.ID, "CTF101", "")
	database.MustAddClassMember(t, store.ORM, class.ID, student.ID)

	challenge := database.MustCreateChallenge(t, store.ORM, teacher.ID, "Secret", "crypto")
	revision := database.MustCreateRevision(t, store.ORM, challenge.ID, teacher.ID, "flag{test}", model.ChallengeTypeStaticAttachment)
	now := time.Now().Add(-time.Hour)
	deadline := time.Now().Add(time.Hour)
	training := database.MustCreateTraining(t, store.ORM, teacher.ID, class.ID, "Week1", &now, &deadline, model.TrainingPublished)
	tc := database.MustAddTrainingChallenge(t, store.ORM, training.ID, revision.ID, 100, 1)

	// Teacher submitting should fail (forbidden).
	_, err := service.Submit(context.Background(), teacher, tc.ID, "flag{test}")
	if err != submission.ErrForbidden {
		t.Errorf("teacher submit: error = %v, want ErrForbidden", err)
	}

	// Outsider not in class should fail (forbidden).
	_, err = service.Submit(context.Background(), outsider, tc.ID, "flag{test}")
	if err != submission.ErrForbidden {
		t.Errorf("outsider submit: error = %v, want ErrForbidden", err)
	}

	// Class member should succeed.
	result, err := service.Submit(context.Background(), student, tc.ID, "flag{test}")
	if err != nil {
		t.Fatalf("student submit: unexpected error: %v", err)
	}
	if result.Result != model.SubmissionCorrect {
		t.Errorf("result = %s, want correct", result.Result)
	}
}

func TestSubmit_TrainingClosed(t *testing.T) {
	store := database.NewTestStore(t)
	service := submission.NewService(store.ORM)

	teacher := database.MustCreateUser(t, store.ORM, "teacher", model.RoleTeacher)
	student := database.MustCreateUser(t, store.ORM, "student", model.RoleStudent)
	class := database.MustCreateClass(t, store.ORM, teacher.ID, "CTF101", "")
	database.MustAddClassMember(t, store.ORM, class.ID, student.ID)

	challenge := database.MustCreateChallenge(t, store.ORM, teacher.ID, "Past Due", "web")
	revision := database.MustCreateRevision(t, store.ORM, challenge.ID, teacher.ID, "flag{test}", model.ChallengeTypeStaticAttachment)
	now := time.Now().Add(-2 * time.Hour)
	deadline := time.Now().Add(-time.Hour) // Deadline passed.
	training := database.MustCreateTraining(t, store.ORM, teacher.ID, class.ID, "Week1", &now, &deadline, model.TrainingPublished)
	tc := database.MustAddTrainingChallenge(t, store.ORM, training.ID, revision.ID, 100, 1)

	_, err := service.Submit(context.Background(), student, tc.ID, "flag{test}")
	if err != submission.ErrConflict {
		t.Errorf("error = %v, want ErrConflict", err)
	}
}

func TestSubmit_RateLimitCountsDuplicates(t *testing.T) {
	store := database.NewTestStore(t)
	service := submission.NewService(store.ORM)

	teacher := database.MustCreateUser(t, store.ORM, "teacher", model.RoleTeacher)
	student := database.MustCreateUser(t, store.ORM, "student", model.RoleStudent)
	class := database.MustCreateClass(t, store.ORM, teacher.ID, "CTF101", "")
	database.MustAddClassMember(t, store.ORM, class.ID, student.ID)

	challenge := database.MustCreateChallenge(t, store.ORM, teacher.ID, "Solved Spam", "web")
	revision := database.MustCreateRevision(t, store.ORM, challenge.ID, teacher.ID, "flag{test}", model.ChallengeTypeStaticAttachment)
	now := time.Now().Add(-time.Hour)
	deadline := time.Now().Add(time.Hour)
	training := database.MustCreateTraining(t, store.ORM, teacher.ID, class.ID, "Week1", &now, &deadline, model.TrainingPublished)
	tc := database.MustAddTrainingChallenge(t, store.ORM, training.ID, revision.ID, 100, 1)

	if result, err := service.Submit(context.Background(), student, tc.ID, "flag{test}"); err != nil || result.Result != model.SubmissionCorrect {
		t.Fatalf("solve: result = %v, err = %v, want correct", result.Result, err)
	}

	// Re-submitting after the solve yields duplicates; they must consume
	// rate-limit quota so a solved challenge cannot be spammed unthrottled.
	for i := 0; i < 5; i++ {
		result, err := service.Submit(context.Background(), student, tc.ID, "flag{test}")
		if err != nil {
			t.Fatalf("duplicate %d: unexpected error: %v", i, err)
		}
		if result.Result != model.SubmissionDuplicate {
			t.Errorf("duplicate %d: result = %s, want duplicate", i, result.Result)
		}
	}

	result, err := service.Submit(context.Background(), student, tc.ID, "flag{test}")
	if err != nil {
		t.Fatalf("throttled attempt: unexpected error: %v", err)
	}
	if result.Result != model.SubmissionRateLimited {
		t.Errorf("result = %s, want rate_limited", result.Result)
	}
}

// TestSubmit_HighConcurrencyIdempotence 验证高并发场景下提交幂等性：
// 10 个 goroutine 同时提交同一正确 flag，只产生一次计分、进度只更新一次。
// 必须在 go test -race 下通过，确保无数据竞争。
func TestSubmit_HighConcurrencyIdempotence(t *testing.T) {
	store := database.NewTestStore(t)
	service := submission.NewService(store.ORM)

	teacher := database.MustCreateUser(t, store.ORM, "teacher", model.RoleTeacher)
	student := database.MustCreateUser(t, store.ORM, "student", model.RoleStudent)
	class := database.MustCreateClass(t, store.ORM, teacher.ID, "CTF101", "")
	database.MustAddClassMember(t, store.ORM, class.ID, student.ID)

	challenge := database.MustCreateChallenge(t, store.ORM, teacher.ID, "Race Condition", "web")
	revision := database.MustCreateRevision(t, store.ORM, challenge.ID, teacher.ID, "flag{concurrent}", model.ChallengeTypeStaticAttachment)
	now := time.Now().Add(-time.Hour)
	deadline := time.Now().Add(time.Hour)
	training := database.MustCreateTraining(t, store.ORM, teacher.ID, class.ID, "Week1", &now, &deadline, model.TrainingPublished)
	tc := database.MustAddTrainingChallenge(t, store.ORM, training.ID, revision.ID, 100, 1)

	// 10 个 goroutine 同时提交同一正确 flag
	const workers = 10
	var wg sync.WaitGroup
	results := make([]submission.Result, workers)
	errors := make([]error, workers)
	wg.Add(workers)

	for i := 0; i < workers; i++ {
		go func(idx int) {
			defer wg.Done()
			result, err := service.Submit(context.Background(), student, tc.ID, "flag{concurrent}")
			results[idx] = result
			errors[idx] = err
		}(i)
	}
	wg.Wait()

	// 统计结果
	correctCount := 0
	duplicateCount := 0
	rateLimitedCount := 0
	errorCount := 0
	for i, err := range errors {
		if err != nil {
			errorCount++
			t.Logf("worker %d error: %v", i, err)
			continue
		}
		switch results[i].Result {
		case model.SubmissionCorrect:
			correctCount++
		case model.SubmissionDuplicate:
			duplicateCount++
		case model.SubmissionRateLimited:
			// 重复提交计入限流配额（d90cbd2），并发迟到者被限流是合法结果
			rateLimitedCount++
		default:
			t.Errorf("worker %d: unexpected result %s", i, results[i].Result)
		}
	}

	// 断言：恰好 1 个 correct，其余为 duplicate/rate_limited（不应出现多个 correct）
	if correctCount != 1 {
		t.Errorf("correct submissions = %d, want exactly 1 (idempotence violated)", correctCount)
	}
	if correctCount+duplicateCount+rateLimitedCount+errorCount != workers {
		t.Errorf("total results = %d, want %d", correctCount+duplicateCount+rateLimitedCount+errorCount, workers)
	}

	// 验证最终状态：进度只完成一次
	var progress model.StudentChallengeProgress
	if err := store.ORM.First(&progress, "student_id = ? AND training_challenge_id = ?", student.ID, tc.ID).Error; err != nil {
		t.Fatalf("load progress: %v", err)
	}
	if progress.Status != model.ProgressSolved {
		t.Errorf("final status = %s, want solved", progress.Status)
	}

	// 验证数据库中 correct 提交记录恰好 1 条
	var correctSubmissions int64
	if err := store.ORM.Model(&model.Submission{}).
		Where("progress_id = ? AND result = ?", progress.ID, model.SubmissionCorrect).
		Count(&correctSubmissions).Error; err != nil {
		t.Fatalf("count correct submissions: %v", err)
	}
	if correctSubmissions != 1 {
		t.Errorf("correct submission records = %d, want 1", correctSubmissions)
	}
}

// TestSubmit_RateLimitedRecordsDoNotExtendWindow 验证限流窗口只统计 wrong/duplicate 提交，
// rate_limited 记录本身不计入配额：被限流期间的重试不会持续刷新窗口把学生锁死。
// 通过直接回拨已有 wrong 记录的 created_at 模拟窗口滑动，不依赖服务内部时钟注入。
func TestSubmit_RateLimitedRecordsDoNotExtendWindow(t *testing.T) {
	store := database.NewTestStore(t)
	service := submission.NewService(store.ORM)

	teacher := database.MustCreateUser(t, store.ORM, "teacher", model.RoleTeacher)
	student := database.MustCreateUser(t, store.ORM, "student", model.RoleStudent)
	class := database.MustCreateClass(t, store.ORM, teacher.ID, "CTF101", "")
	database.MustAddClassMember(t, store.ORM, class.ID, student.ID)

	challenge := database.MustCreateChallenge(t, store.ORM, teacher.ID, "Window Slide", "web")
	revision := database.MustCreateRevision(t, store.ORM, challenge.ID, teacher.ID, "flag{secret}", model.ChallengeTypeStaticAttachment)
	start := time.Now().Add(-time.Hour)
	deadline := time.Now().Add(time.Hour)
	training := database.MustCreateTraining(t, store.ORM, teacher.ID, class.ID, "Week1", &start, &deadline, model.TrainingPublished)
	tc := database.MustAddTrainingChallenge(t, store.ORM, training.ID, revision.ID, 100, 1)

	// 5 次 wrong 用满配额，第 6 次起被限流；限流期间再重试 3 次，产生多条 rate_limited 记录。
	for i := 0; i < 5; i++ {
		result, err := service.Submit(context.Background(), student, tc.ID, "flag{wrong}")
		if err != nil {
			t.Fatalf("wrong attempt %d: %v", i, err)
		}
		if result.Result != model.SubmissionWrong {
			t.Fatalf("attempt %d: result = %s, want wrong", i, result.Result)
		}
	}
	for i := 0; i < 4; i++ {
		result, err := service.Submit(context.Background(), student, tc.ID, "flag{retry}")
		if err != nil {
			t.Fatalf("throttled retry %d: %v", i, err)
		}
		if result.Result != model.SubmissionRateLimited {
			t.Fatalf("retry %d: result = %s, want rate_limited", i, result.Result)
		}
	}

	// 把 5 条 wrong 回拨出窗口，rate_limited 记录保持在窗口内。
	// 若窗口错误地统计 rate_limited 记录，下一次提交仍会被拒。
	if err := store.ORM.Model(&model.Submission{}).
		Where("result = ?", model.SubmissionWrong).
		Update("created_at", time.Now().Add(-2*time.Minute)).Error; err != nil {
		t.Fatalf("backdate wrong submissions: %v", err)
	}

	result, err := service.Submit(context.Background(), student, tc.ID, "flag{after_window}")
	if err != nil {
		t.Fatalf("submission after window slide: %v", err)
	}
	if result.Result != model.SubmissionWrong {
		t.Errorf("result = %s, want wrong (rate_limited records must not extend the window)", result.Result)
	}
}
