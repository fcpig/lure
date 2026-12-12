package ai_test

import (
	"context"
	"regexp"
	"testing"
	"time"

	"github.com/google/uuid"
	"lure.local/server/internal/ai"
	"lure.local/server/internal/arena"
	"lure.local/server/internal/database"
	"lure.local/server/internal/deploymentplan"
	"lure.local/server/internal/instances"
	"lure.local/server/internal/model"
	"lure.local/server/internal/submission"
)

func TestQuestionAuthoring_DeploysIdempotentTeacherOwnedChallenge(t *testing.T) {
	store := database.NewTestStore(t)
	teacher := database.MustCreateUser(t, store.ORM, "authoring_teacher", model.RoleTeacher)
	service := ai.NewService(store.ORM, func(context.Context) (ai.Settings, error) { return ai.Settings{}, nil })

	const requirement = "生成一道调试信息泄露入门练习"
	artifact, err := service.GenerateQuestionArtifact(context.Background(), teacher, ai.QuestionGenerationInput{Requirement: requirement})
	if err != nil || artifact.Status != "generated" {
		t.Fatalf("generate template: %s (%v)", artifact.Status, err)
	}
	deploymentID := uuid.NewString()
	input := ai.QuestionDeploymentInput{
		DeploymentID: deploymentID, Requirement: requirement,
		Title: artifact.Title, FileName: artifact.FileName, Language: artifact.Language,
		Summary: artifact.Summary, Content: artifact.Content, Deployment: artifact.Deployment,
	}
	deployed, err := service.DeployQuestion(context.Background(), teacher, input)
	if err != nil {
		t.Fatalf("deploy question: %v", err)
	}
	if deployed.ID != deploymentID || deployed.ChallengeID == "" || deployed.RevisionID == "" || !deployed.Deployment.Deployable || deployed.Deployment.AccessMode != "private" {
		t.Fatalf("unexpected deployment: %#v", deployed)
	}
	var revision model.ChallengeRevision
	if err := store.ORM.First(&revision, "id = ?", deployed.RevisionID).Error; err != nil {
		t.Fatalf("load deployed revision: %v", err)
	}
	if revision.Type != model.ChallengeTypeDynamicContainer || revision.ExposePort != 8080 || revision.Image == "" || revision.RuntimeTemplate != deploymentplan.RuntimeBasicWeb {
		t.Fatalf("unexpected runtime revision: %#v", revision)
	}
	var asset model.ChallengeRuntimeAsset
	if err := store.ORM.First(&asset, "revision_id = ?", revision.ID).Error; err != nil || asset.Content == "" {
		t.Fatalf("runtime asset=%#v err=%v", asset, err)
	}
	second, err := service.DeployQuestion(context.Background(), teacher, input)
	if err != nil || second.RevisionID != revision.ID || second.ChallengeID != deployed.ChallengeID {
		t.Fatalf("idempotent deploy=%#v err=%v", second, err)
	}
	input.DeploymentID = "not-a-uuid"
	if _, err := service.DeployQuestion(context.Background(), teacher, input); err != ai.ErrInvalidInput {
		t.Fatalf("invalid deployment id error = %v", err)
	}
}

func TestQuestionAuthoring_DeploysAuditedBasicWebRuntime(t *testing.T) {
	store := database.NewTestStore(t)
	teacher := database.MustCreateUser(t, store.ORM, "basic_web_author", model.RoleTeacher)
	service := ai.NewService(store.ORM, func(context.Context) (ai.Settings, error) { return ai.Settings{}, nil })
	plan := deploymentplan.Normalize(deploymentplan.Suggestion{Difficulty: deploymentplan.DifficultyEasy, RuntimeTemplate: deploymentplan.RuntimeBasicWeb})
	scenario := `{"schemaVersion":"1.0","template":"idor","title":"越权查看资料","background":"普通用户只应查看自己的资料。","task":"找到受保护的另一条资料。","hint":"观察对象编号。","visibleLabel":"我的资料","hiddenLabel":"内部资料"}`

	deployed, err := service.DeployQuestion(context.Background(), teacher, ai.QuestionDeploymentInput{
		DeploymentID: uuid.NewString(), Title: "越权查看资料", FileName: "scenario.json", Language: "json",
		Summary: "IDOR 入门练习，建议 10 分钟", Requirement: "生成一道基础越权题", Content: scenario, Deployment: &plan,
	})
	if err != nil {
		t.Fatalf("deploy basic web question: %v", err)
	}
	var revision model.ChallengeRevision
	if err := store.ORM.First(&revision, "id = ?", deployed.RevisionID).Error; err != nil {
		t.Fatal(err)
	}
	if revision.RuntimeTemplate != deploymentplan.RuntimeBasicWeb || revision.Image != "python:3.13-slim" || revision.ExposePort != 8080 || revision.NetworkMode != deploymentplan.AccessPrivate {
		t.Fatalf("runtime was not selected from the fixed allow-list: %#v", revision)
	}
	var asset model.ChallengeRuntimeAsset
	if err := store.ORM.First(&asset, "revision_id = ?", revision.ID).Error; err != nil {
		t.Fatal(err)
	}
	if asset.FileName != "scenario.json" || asset.Content == "" || regexp.MustCompile(`(?i)flag\s*\{`).MatchString(asset.Content) {
		t.Fatalf("unsafe scenario persisted: %#v", asset)
	}
}

func TestQuestionAuthoring_RejectsLegacyHTML(t *testing.T) {
	store := database.NewTestStore(t)
	teacher := database.MustCreateUser(t, store.ORM, "loop_teacher", model.RoleTeacher)
	authoring := ai.NewService(store.ORM, func(context.Context) (ai.Settings, error) { return ai.Settings{}, nil })

	_, err := authoring.DeployQuestion(context.Background(), teacher, ai.QuestionDeploymentInput{
		DeploymentID: uuid.NewString(),
		Title:        "钓鱼邮件识别模拟",
		FileName:     "phishing.html",
		Language:     "html",
		Summary:      "5 分钟入门互动练习",
		Requirement:  "生成一个可点击选项的钓鱼邮件识别模拟",
		Content:      `<!doctype html><html><head><meta charset="utf-8"><title>钓鱼邮件识别</title></head><body><p>模拟环境：找出可疑邮件。</p><button onclick="this.textContent='练习完成'">选择可疑邮件</button></body></html>`,
	})
	if err != ai.ErrInvalidInput {
		t.Fatalf("legacy HTML must not be published: %v", err)
	}
}

func TestQuestionAuthoring_BasicWebStudentPracticeClosesLoop(t *testing.T) {
	store := database.NewTestStore(t)
	teacher := database.MustCreateUser(t, store.ORM, "dynamic_loop_teacher", model.RoleTeacher)
	student := database.MustCreateUser(t, store.ORM, "dynamic_loop_student", model.RoleStudent)
	authoring := ai.NewService(store.ORM, func(context.Context) (ai.Settings, error) { return ai.Settings{}, nil })
	plan := deploymentplan.Normalize(deploymentplan.Suggestion{RuntimeTemplate: deploymentplan.RuntimeBasicWeb})
	deployed, err := authoring.DeployQuestion(context.Background(), teacher, ai.QuestionDeploymentInput{
		DeploymentID: uuid.NewString(), Title: "越权查看资料", FileName: "scenario.json", Language: "json",
		Summary: "IDOR 入门练习", Requirement: "生成一道简单越权题", Deployment: &plan,
		Content: `{"schemaVersion":"1.0","template":"idor","title":"越权查看资料","background":"普通用户只应查看自己的资料。","task":"找到受保护的另一条资料。","hint":"观察对象编号。","visibleLabel":"我的资料","hiddenLabel":"内部资料"}`,
	})
	if err != nil {
		t.Fatalf("teacher deploy: %v", err)
	}

	provider := arena.NewMemoryProvider(time.Hour)
	runtime := instances.NewService(store.ORM, provider)
	judge := submission.NewService(store.ORM)
	judge.SetInstanceDestroyer(runtime)
	instance, err := runtime.CreatePracticeInstance(context.Background(), student, deployed.ChallengeID, deployed.RevisionID)
	if err != nil {
		t.Fatalf("student start: %v", err)
	}
	entry, err := runtime.Proxy(context.Background(), student, instance.ID, arena.HTTPRequest{Method: "GET", Path: "/"})
	if err != nil || regexp.MustCompile(`flag\{[0-9a-f]{32}\}`).Match(entry.Body) {
		t.Fatalf("entry leaked the per-student flag: response=%#v err=%v", entry, err)
	}
	solved, err := runtime.Proxy(context.Background(), student, instance.ID, arena.HTTPRequest{Method: "GET", Path: "/profile", RawQuery: "id=1002"})
	if err != nil {
		t.Fatalf("solve dynamic route: %v", err)
	}
	flag := regexp.MustCompile(`flag\{[0-9a-f]{32}\}`).FindString(string(solved.Body))
	if flag == "" {
		t.Fatalf("dynamic route did not return the injected flag: %s", solved.Body)
	}
	result, err := judge.PracticeInstance(context.Background(), student, instance.ID, flag)
	if err != nil || result.Result != model.SubmissionCorrect || !result.ChallengeSolved {
		t.Fatalf("submit dynamic flag: result=%#v err=%v", result, err)
	}
	closed, err := runtime.Get(context.Background(), student, instance.ID)
	if err != nil || closed.Status != model.InstanceDeleting {
		t.Fatalf("solved dynamic instance remained active: view=%#v err=%v", closed, err)
	}
}
