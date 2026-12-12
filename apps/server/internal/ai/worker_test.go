package ai_test

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"lure.local/server/internal/ai"
	"lure.local/server/internal/model"
)

const validReviewOutput = `## 训练过程还原
记录显示学生启动实例后提交了两次。
## 主要卡点与知识缺口
错误提交集中在前十分钟。
## 漏洞原理与防御
SQL 注入源于未过滤的用户输入。
## 提示效果
本次训练无提示使用记录。
## 下一步学习建议
建议练习参数化查询。`

const validAnalysisOutput = `## 总体概况
班级完成率为 50%。
## 共性薄弱点
多数学生卡在列数判断。
## 题目难度反馈
第 1 题难度适中。
## 教学建议
建议补讲 UNION 注入。`

// fakeClient implements the small model API boundary so worker tests run
// without a network or provider SDK.
type fakeClient struct {
	mu     sync.Mutex
	calls  int
	system string
	user   string
	output func(call int) (string, error)
}

func (fake *fakeClient) Generate(_ context.Context, request ai.GenerationRequest) (ai.GenerationResponse, error) {
	fake.mu.Lock()
	fake.calls++
	call := fake.calls
	fake.user = request.Prompt
	fake.system = request.SystemPrompt
	fake.mu.Unlock()
	text, err := fake.output(call)
	if err != nil {
		return ai.GenerationResponse{}, err
	}
	return ai.GenerationResponse{Content: text, ModelVersion: "fake-model-1"}, nil
}

func newWorker(service *ai.Service, fake *fakeClient) *ai.Worker {
	return ai.NewWorker(service, func(context.Context, ai.Settings) (ai.ModelClient, error) {
		return fake, nil
	})
}

func mustReport(t *testing.T, world fixture, id string) model.AIReport {
	t.Helper()
	var report model.AIReport
	if err := world.db.First(&report, "id = ?", id).Error; err != nil {
		t.Fatalf("load report: %v", err)
	}
	return report
}

func TestWorker_CompletesTrainingReview(t *testing.T) {
	world := newFixture(t)
	service := ai.NewService(world.db, enabledSettings)
	fake := &fakeClient{output: func(int) (string, error) { return validReviewOutput, nil }}

	report, err := service.RequestReview(context.Background(), world.student, world.progress.ID, false)
	if err != nil {
		t.Fatalf("request review: %v", err)
	}
	if err := newWorker(service, fake).Sweep(context.Background()); err != nil {
		t.Fatalf("sweep: %v", err)
	}

	stored := mustReport(t, world, report.ID)
	if stored.Status != model.AIReportCompleted {
		t.Fatalf("expected completed, got %s (%s)", stored.Status, stored.FailureReason)
	}
	if stored.Content != validReviewOutput {
		t.Fatalf("unexpected content: %q", stored.Content)
	}
	if stored.PromptVersion != ai.PromptVersionReview || stored.ModelVersion != "fake-model-1" {
		t.Fatalf("unexpected versions: %+v", stored)
	}
	if fake.calls != 1 {
		t.Fatalf("expected 1 model call, got %d", fake.calls)
	}
	if !strings.Contains(fake.system, "只能引用 JSON 中出现的事件") {
		t.Fatalf("system prompt not delivered: %q", fake.system)
	}
}

// The evidence payload must whitelist deterministic facts only: no flags, no
// hashes, no entry URLs — and it must declare the missing evidence types.
func TestWorker_ReviewEvidenceExcludesSecrets(t *testing.T) {
	world := newFixture(t)
	service := ai.NewService(world.db, enabledSettings)
	fake := &fakeClient{output: func(int) (string, error) { return validReviewOutput, nil }}
	ctx := context.Background()

	started := time.Now().Add(-30 * time.Minute).UTC()
	instance := model.ArenaInstance{
		ProgressID:          &world.progress.ID,
		OwnerID:             world.student.ID,
		ChallengeRevisionID: world.revision.ID,
		Provider:            "memory",
		Status:              model.InstanceDestroyed,
		EntryURL:            "127.0.0.1:41234",
		StartedAt:           &started,
	}
	if err := world.db.Create(&instance).Error; err != nil {
		t.Fatalf("create instance: %v", err)
	}
	events := []model.AuditLog{
		{ActorID: &world.student.ID, Action: "arena.instance_reserve", Target: "arena_instance", TargetID: instance.ID},
		{ActorID: &world.student.ID, Action: "arena.instance_renew", Target: "arena_instance", TargetID: instance.ID},
		{Action: "arena.instance_auto_destroy", Target: "arena_instance", TargetID: instance.ID, Detail: "solved"},
	}
	for i := range events {
		if err := world.db.Create(&events[i]).Error; err != nil {
			t.Fatalf("create audit event: %v", err)
		}
	}
	submissions := []model.Submission{
		{ProgressID: world.progress.ID, Result: model.SubmissionWrong, AnswerHash: "deadbeef-wrong-hash"},
		{ProgressID: world.progress.ID, Result: model.SubmissionCorrect, AnswerHash: "deadbeef-correct-hash"},
	}
	for i := range submissions {
		if err := world.db.Create(&submissions[i]).Error; err != nil {
			t.Fatalf("create submission: %v", err)
		}
	}

	if _, err := service.RequestReview(ctx, world.student, world.progress.ID, false); err != nil {
		t.Fatalf("request review: %v", err)
	}
	if err := newWorker(service, fake).Sweep(ctx); err != nil {
		t.Fatalf("sweep: %v", err)
	}

	payload := fake.user
	for _, want := range []string{`"result":"wrong"`, `"result":"correct"`, `"event":"renewed"`, `"event":"auto_destroyed"`, `"hintsUsed":[]`, `"hints"`, `"category":"web"`} {
		if !strings.Contains(payload, want) {
			t.Fatalf("payload missing %q:\n%s", want, payload)
		}
	}
	var revision model.ChallengeRevision
	if err := world.db.First(&revision, "id = ?", world.revision.ID).Error; err != nil {
		t.Fatalf("load revision: %v", err)
	}
	for _, banned := range []string{"flag{demo-static}", "flag{demo-dynamic}", revision.FlagHash,
		world.progress.DynamicFlagHash, "127.0.0.1:41234", "deadbeef-wrong-hash", "deadbeef-correct-hash", revision.Title} {
		if banned == "" {
			t.Fatal("fixture produced empty banned value; assertion would be vacuous")
		}
		if strings.Contains(payload, banned) {
			t.Fatalf("payload leaked %q:\n%s", banned, payload)
		}
	}
}

// The class aggregate must stay anonymous: aggregate numbers in, usernames,
// e-mails and user IDs never.
func TestWorker_ClassAggregateIsAnonymous(t *testing.T) {
	world := newFixture(t)
	service := ai.NewService(world.db, enabledSettings)
	fake := &fakeClient{output: func(int) (string, error) { return validAnalysisOutput, nil }}
	ctx := context.Background()

	if err := world.db.Create(&model.Submission{ProgressID: world.progress.ID, Result: model.SubmissionWrong, AnswerHash: "h"}).Error; err != nil {
		t.Fatalf("create submission: %v", err)
	}
	report, err := service.RequestClassAnalysis(ctx, world.teacher, world.class.ID, world.training.ID, false)
	if err != nil {
		t.Fatalf("request analysis: %v", err)
	}
	if err := newWorker(service, fake).Sweep(ctx); err != nil {
		t.Fatalf("sweep: %v", err)
	}
	if stored := mustReport(t, world, report.ID); stored.Status != model.AIReportCompleted {
		t.Fatalf("expected completed, got %s (%s)", stored.Status, stored.FailureReason)
	}

	payload := fake.user
	for _, want := range []string{`"memberCount":2`, `"solvedCount":1`, `"wrongSubmissions":1`, `"category":"web"`} {
		if !strings.Contains(payload, want) {
			t.Fatalf("payload missing %q:\n%s", want, payload)
		}
	}
	for _, banned := range []string{"student_one", "student_two", "teacher_one", "第一周训练", "Test Challenge",
		world.student.ID, world.other.ID, world.student.Email} {
		if strings.Contains(payload, banned) {
			t.Fatalf("payload leaked %q:\n%s", banned, payload)
		}
	}
}

func TestWorker_NonRetryableFailureIsNotRetried(t *testing.T) {
	world := newFixture(t)
	service := ai.NewService(world.db, enabledSettings)
	fake := &fakeClient{output: func(int) (string, error) { return "", errors.New("upstream boom") }}
	ctx := context.Background()

	report, err := service.RequestReview(ctx, world.student, world.progress.ID, false)
	if err != nil {
		t.Fatalf("request review: %v", err)
	}
	if err := newWorker(service, fake).Sweep(ctx); err != nil {
		t.Fatalf("sweep: %v", err)
	}

	stored := mustReport(t, world, report.ID)
	if stored.Status != model.AIReportFailed || stored.FailureReason != "ai_call_failed" {
		t.Fatalf("expected ai_call_failed, got %+v", stored)
	}
	if fake.calls != 1 {
		t.Fatalf("non-retryable failures must make exactly 1 model call, got %d", fake.calls)
	}
	var auditCount int64
	if err := world.db.Model(&model.AuditLog{}).
		Where("action = ? AND target_id = ?", "ai.report_failed", report.ID).Count(&auditCount).Error; err != nil {
		t.Fatalf("count audit: %v", err)
	}
	if auditCount != 1 {
		t.Fatalf("expected 1 failure audit record, got %d", auditCount)
	}
}

func TestWorker_RetriesGatewayFailureAtMostTwice(t *testing.T) {
	world := newFixture(t)
	service := ai.NewService(world.db, enabledSettings)
	fake := &fakeClient{output: func(int) (string, error) {
		return "", &ai.ProviderError{Kind: ai.ProviderFailureUpstream, StatusCode: 502, Err: errors.New("gateway")}
	}}
	report, err := service.RequestReview(context.Background(), world.student, world.progress.ID, false)
	if err != nil {
		t.Fatal(err)
	}
	if err := newWorker(service, fake).Sweep(context.Background()); err != nil {
		t.Fatal(err)
	}
	if fake.calls != 3 {
		t.Fatalf("gateway failure calls = %d, want bounded retry count 3", fake.calls)
	}
	if stored := mustReport(t, world, report.ID); stored.Status != model.AIReportFailed {
		t.Fatalf("gateway failure report = %#v", stored)
	}
}

func TestWorker_InvalidOutputFails(t *testing.T) {
	world := newFixture(t)
	service := ai.NewService(world.db, enabledSettings)
	fake := &fakeClient{output: func(int) (string, error) { return "缺少必需小节的输出", nil }}
	ctx := context.Background()

	report, err := service.RequestReview(ctx, world.student, world.progress.ID, false)
	if err != nil {
		t.Fatalf("request review: %v", err)
	}
	if err := newWorker(service, fake).Sweep(ctx); err != nil {
		t.Fatalf("sweep: %v", err)
	}

	stored := mustReport(t, world, report.ID)
	if stored.Status != model.AIReportFailed || stored.FailureReason != "invalid_output" {
		t.Fatalf("expected invalid_output, got %+v", stored)
	}
	if fake.calls != 1 {
		t.Fatalf("invalid output must not repeat a billable call, got %d", fake.calls)
	}
}

func TestWorker_DisabledFailsPendingReports(t *testing.T) {
	world := newFixture(t)
	service := ai.NewService(world.db, disabledSettings)
	fake := &fakeClient{output: func(int) (string, error) { return validReviewOutput, nil }}

	report := model.AIReport{Kind: model.AIReportKindTrainingReview, SubjectID: world.progress.ID, Status: model.AIReportPending}
	if err := world.db.Create(&report).Error; err != nil {
		t.Fatalf("create report: %v", err)
	}
	if err := newWorker(service, fake).Sweep(context.Background()); err != nil {
		t.Fatalf("sweep: %v", err)
	}

	if stored := mustReport(t, world, report.ID); stored.Status != model.AIReportFailed || stored.FailureReason != "ai_disabled" {
		t.Fatalf("expected ai_disabled failure, got %+v", stored)
	}
	if fake.calls != 0 {
		t.Fatalf("expected no model calls while disabled, got %d", fake.calls)
	}
}

func TestWorker_RecoversStuckRunningReports(t *testing.T) {
	world := newFixture(t)
	service := ai.NewService(world.db, enabledSettings)
	fake := &fakeClient{output: func(int) (string, error) { return validReviewOutput, nil }}

	report := model.AIReport{Kind: model.AIReportKindTrainingReview, SubjectID: world.progress.ID, Status: model.AIReportRunning}
	if err := world.db.Create(&report).Error; err != nil {
		t.Fatalf("create report: %v", err)
	}
	stale := time.Now().Add(-20 * time.Minute)
	if err := world.db.Model(&model.AIReport{}).Where("id = ?", report.ID).
		UpdateColumn("updated_at", stale).Error; err != nil {
		t.Fatalf("backdate report: %v", err)
	}

	if err := newWorker(service, fake).Sweep(context.Background()); err != nil {
		t.Fatalf("sweep: %v", err)
	}
	stored := mustReport(t, world, report.ID)
	if stored.Status != model.AIReportFailed || stored.FailureReason != "worker_interrupted" {
		t.Fatalf("expected worker_interrupted, got %+v", stored)
	}
}
