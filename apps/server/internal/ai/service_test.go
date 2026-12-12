package ai_test

import (
	"context"
	"testing"
	"time"

	"gorm.io/gorm"
	"lure.local/server/internal/ai"
	"lure.local/server/internal/database"
	"lure.local/server/internal/flags"
	"lure.local/server/internal/model"
)

func enabledSettings(context.Context) (ai.Settings, error) {
	return ai.Settings{Enabled: true, APIBaseURL: "https://ai.example.test/generate", Model: "lure-test"}, nil
}

func disabledSettings(context.Context) (ai.Settings, error) {
	return ai.Settings{Enabled: false}, nil
}

// fixture wires a full teacher/student/class/training/challenge graph plus a
// solved progress row, the smallest world both AI report kinds need.
type fixture struct {
	db       *gorm.DB
	teacher  model.User
	student  model.User
	other    model.User
	class    model.Class
	training model.Training
	link     model.TrainingChallenge
	revision model.ChallengeRevision
	progress model.StudentChallengeProgress
}

func newFixture(t *testing.T) fixture {
	t.Helper()
	store := database.NewTestStore(t)
	db := store.ORM
	teacher := database.MustCreateUser(t, db, "teacher_one", model.RoleTeacher)
	student := database.MustCreateUser(t, db, "student_one", model.RoleStudent)
	other := database.MustCreateUser(t, db, "student_two", model.RoleStudent)
	class := database.MustCreateClass(t, db, teacher.ID, "Web 安全一班", "")
	database.MustAddClassMember(t, db, class.ID, student.ID)
	database.MustAddClassMember(t, db, class.ID, other.ID)
	challenge := database.MustCreateChallenge(t, db, teacher.ID, "SQL 注入入门", "web")
	revision := database.MustCreateRevision(t, db, challenge.ID, teacher.ID, "flag{demo-static}", model.ChallengeTypeDynamicContainer)
	// The helper only hashes flags for static challenge types; set one here so
	// leak assertions against the static hash are never vacuous.
	revision.FlagHash = flags.Hash("flag{demo-static}")
	if err := db.Model(&model.ChallengeRevision{}).Where("id = ?", revision.ID).
		Update("flag_hash", revision.FlagHash).Error; err != nil {
		t.Fatalf("set revision flag hash: %v", err)
	}
	openAt := time.Now().Add(-2 * time.Hour)
	deadline := time.Now().Add(2 * time.Hour)
	training := database.MustCreateTraining(t, db, teacher.ID, class.ID, "第一周训练", &openAt, &deadline, model.TrainingPublished)
	link := database.MustAddTrainingChallenge(t, db, training.ID, revision.ID, 100, 1)

	solvedAt := time.Now().UTC()
	progress := model.StudentChallengeProgress{
		StudentID:           student.ID,
		TrainingChallengeID: link.ID,
		Status:              model.ProgressSolved,
		DynamicFlagHash:     flags.Hash("flag{demo-dynamic}"),
		SolvedAt:            &solvedAt,
	}
	if err := db.Create(&progress).Error; err != nil {
		t.Fatalf("create progress: %v", err)
	}
	return fixture{db: db, teacher: teacher, student: student, other: other,
		class: class, training: training, link: link, revision: revision, progress: progress}
}

func TestRequestReview_DisabledReturnsErrDisabled(t *testing.T) {
	world := newFixture(t)
	service := ai.NewService(world.db, disabledSettings)
	if _, err := service.RequestReview(context.Background(), world.student, world.progress.ID, false); err != ai.ErrDisabled {
		t.Fatalf("expected ErrDisabled, got %v", err)
	}
}

func TestRequestReview_OwnershipAndSolvedGuards(t *testing.T) {
	world := newFixture(t)
	service := ai.NewService(world.db, enabledSettings)
	ctx := context.Background()

	if _, err := service.RequestReview(ctx, world.other, world.progress.ID, false); err != ai.ErrForbidden {
		t.Fatalf("other student: expected ErrForbidden, got %v", err)
	}
	if _, err := service.RequestReview(ctx, world.teacher, world.progress.ID, false); err != ai.ErrForbidden {
		t.Fatalf("teacher: expected ErrForbidden, got %v", err)
	}
	if _, err := service.RequestReview(ctx, world.student, "00000000-0000-0000-0000-000000000000", false); err != ai.ErrNotFound {
		t.Fatalf("missing progress: expected ErrNotFound, got %v", err)
	}

	pending := model.StudentChallengeProgress{StudentID: world.other.ID, TrainingChallengeID: world.link.ID, Status: model.ProgressPending}
	if err := world.db.Create(&pending).Error; err != nil {
		t.Fatalf("create pending progress: %v", err)
	}
	if _, err := service.RequestReview(ctx, world.other, pending.ID, false); err != ai.ErrInvalidInput {
		t.Fatalf("unsolved progress: expected ErrInvalidInput, got %v", err)
	}
}

func TestRequestReview_ReuseForceAndRateLimit(t *testing.T) {
	world := newFixture(t)
	service := ai.NewService(world.db, enabledSettings)
	ctx := context.Background()

	first, err := service.RequestReview(ctx, world.student, world.progress.ID, false)
	if err != nil {
		t.Fatalf("first request: %v", err)
	}
	if first.Status != model.AIReportPending || first.Kind != model.AIReportKindTrainingReview || first.SubjectID != world.progress.ID {
		t.Fatalf("unexpected first report: %+v", first)
	}

	again, err := service.RequestReview(ctx, world.student, world.progress.ID, false)
	if err != nil || again.ID != first.ID {
		t.Fatalf("expected pending report reuse, got %+v err=%v", again, err)
	}
	// force while still pending also reuses instead of stacking a duplicate.
	forced, err := service.RequestReview(ctx, world.student, world.progress.ID, true)
	if err != nil || forced.ID != first.ID {
		t.Fatalf("expected pending report reuse on force, got %+v err=%v", forced, err)
	}

	if err := world.db.Model(&model.AIReport{}).Where("id = ?", first.ID).
		Update("status", model.AIReportCompleted).Error; err != nil {
		t.Fatalf("complete report: %v", err)
	}
	reused, err := service.RequestReview(ctx, world.student, world.progress.ID, false)
	if err != nil || reused.ID != first.ID {
		t.Fatalf("expected completed report reuse, got %+v err=%v", reused, err)
	}
	if _, err := service.RequestReview(ctx, world.student, world.progress.ID, true); err != ai.ErrRateLimited {
		t.Fatalf("force inside window: expected ErrRateLimited, got %v", err)
	}

	backdated := time.Now().Add(-11 * time.Minute)
	if err := world.db.Model(&model.AIReport{}).Where("id = ?", first.ID).
		UpdateColumn("created_at", backdated).Error; err != nil {
		t.Fatalf("backdate report: %v", err)
	}
	fresh, err := service.RequestReview(ctx, world.student, world.progress.ID, true)
	if err != nil {
		t.Fatalf("force after window: %v", err)
	}
	if fresh.ID == first.ID || fresh.Status != model.AIReportPending {
		t.Fatalf("expected new pending report, got %+v", fresh)
	}
}

func TestRequestClassAnalysis_Authorization(t *testing.T) {
	world := newFixture(t)
	service := ai.NewService(world.db, enabledSettings)
	ctx := context.Background()

	outsider := database.MustCreateUser(t, world.db, "teacher_two", model.RoleTeacher)
	if _, err := service.RequestClassAnalysis(ctx, outsider, world.class.ID, world.training.ID, false); err != ai.ErrForbidden {
		t.Fatalf("non-owner teacher: expected ErrForbidden, got %v", err)
	}
	otherClass := database.MustCreateClass(t, world.db, outsider.ID, "另一班", "")
	if _, err := service.RequestClassAnalysis(ctx, world.teacher, otherClass.ID, world.training.ID, false); err != ai.ErrForbidden {
		t.Fatalf("foreign class: expected ErrForbidden, got %v", err)
	}
	openAt := time.Now().Add(-time.Hour)
	foreignTraining := database.MustCreateTraining(t, world.db, outsider.ID, otherClass.ID, "别班训练", &openAt, nil, model.TrainingPublished)
	if _, err := service.RequestClassAnalysis(ctx, world.teacher, world.class.ID, foreignTraining.ID, false); err != ai.ErrNotFound {
		t.Fatalf("training outside class: expected ErrNotFound, got %v", err)
	}

	report, err := service.RequestClassAnalysis(ctx, world.teacher, world.class.ID, world.training.ID, false)
	if err != nil {
		t.Fatalf("owner request: %v", err)
	}
	if report.Kind != model.AIReportKindClassAnalysis || report.SubjectID != world.training.ID || report.Status != model.AIReportPending {
		t.Fatalf("unexpected report: %+v", report)
	}
}

func TestRequestClassAnalysis_RejectsInsufficientEvidence(t *testing.T) {
	world := newFixture(t)
	service := ai.NewService(world.db, enabledSettings)
	empty := database.MustCreateTraining(t, world.db, world.teacher.ID, world.class.ID, "空训练", nil, nil, model.TrainingPublished)
	if _, err := service.RequestClassAnalysis(context.Background(), world.teacher, world.class.ID, empty.ID, false); err != ai.ErrInsufficientEvidence {
		t.Fatalf("empty analysis err = %v, want ErrInsufficientEvidence", err)
	}
	var reports int64
	if err := world.db.Model(&model.AIReport{}).Where("kind = ? AND subject_id = ?", model.AIReportKindClassAnalysis, empty.ID).Count(&reports).Error; err != nil {
		t.Fatal(err)
	}
	if reports != 0 {
		t.Fatalf("insufficient analysis queued %d reports", reports)
	}
}

func TestGetAndListReports_Authorization(t *testing.T) {
	world := newFixture(t)
	service := ai.NewService(world.db, enabledSettings)
	ctx := context.Background()

	review, err := service.RequestReview(ctx, world.student, world.progress.ID, false)
	if err != nil {
		t.Fatalf("request review: %v", err)
	}
	analysis, err := service.RequestClassAnalysis(ctx, world.teacher, world.class.ID, world.training.ID, false)
	if err != nil {
		t.Fatalf("request analysis: %v", err)
	}

	if _, err := service.GetReport(ctx, world.student, review.ID); err != nil {
		t.Fatalf("owner reads review: %v", err)
	}
	if _, err := service.GetReport(ctx, world.other, review.ID); err != ai.ErrForbidden {
		t.Fatalf("other student reads review: expected ErrForbidden, got %v", err)
	}
	if _, err := service.GetReport(ctx, world.teacher, analysis.ID); err != nil {
		t.Fatalf("owner teacher reads analysis: %v", err)
	}
	if _, err := service.GetReport(ctx, world.student, analysis.ID); err != ai.ErrForbidden {
		t.Fatalf("student reads analysis: expected ErrForbidden, got %v", err)
	}

	if _, err := service.ListReports(ctx, world.student, "bogus", world.progress.ID); err != ai.ErrInvalidInput {
		t.Fatalf("bogus kind: expected ErrInvalidInput, got %v", err)
	}
	reports, err := service.ListReports(ctx, world.student, model.AIReportKindTrainingReview, world.progress.ID)
	if err != nil || len(reports) != 1 || reports[0].ID != review.ID {
		t.Fatalf("list reviews: got %+v err=%v", reports, err)
	}
	if _, err := service.ListReports(ctx, world.other, model.AIReportKindTrainingReview, world.progress.ID); err != ai.ErrForbidden {
		t.Fatalf("other student lists reviews: expected ErrForbidden, got %v", err)
	}
}
