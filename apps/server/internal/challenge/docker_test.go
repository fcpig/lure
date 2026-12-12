package challenge_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"lure.local/server/internal/challenge"
	"lure.local/server/internal/database"
	"lure.local/server/internal/deploymentplan"
	"lure.local/server/internal/model"
)

func dockerGuide() challenge.DockerTeachingGuideInput {
	return challenge.DockerTeachingGuideInput{
		Principles: "验证对象归属校验是否由服务端正确执行。", LearningObjectives: "建立正常访问基线并比较授权结果。",
		Environment: "仅在题目提供的隔离服务和账号范围内完成验证。", KeyObservations: "比较对象标识变化前后的状态码和响应内容。",
		Steps:          []challenge.DockerGuideStepInput{{Action: "先记录当前账号访问自身对象时的正常响应。", Evidence: "能说明正常状态码和关键页面字段。"}, {Action: "仅改变对象标识并比较授权结果。", Evidence: "能确认响应是否出现可解释的授权差异。"}},
		CommonPitfalls: "不要扫描题目范围外地址，也不要把普通提示当作完成信息。", HintStrategy: "先询问学生观察到的现象，再提示一个最小比较动作。",
	}
}

func TestDockerChallengeLifecyclePinsImageAndUsesPerInstanceFlag(t *testing.T) {
	store := database.NewTestStore(t)
	teacher := database.MustCreateUser(t, store.ORM, "docker_teacher", model.RoleTeacher)
	service := challenge.NewService(store.ORM)
	image := "registry.example.com/team/web:2026-09@sha256:0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	created, err := service.CreateDocker(context.Background(), teacher, challenge.DockerChallengeInput{
		Title: "订单服务越权", Description: "访问不属于当前用户的订单并提交 Flag。", Category: "web",
		Difficulty: "medium", Image: image, Port: 8080, TeachingGuide: dockerGuide(),
	})
	if err != nil {
		t.Fatalf("create docker challenge: %v", err)
	}
	if created.Status != model.RevisionDraft || created.Published || created.Image != image {
		t.Fatalf("unexpected draft: %#v", created)
	}
	if len(created.TeachingGuide.Steps) != 2 || created.TeachingGuide.Steps[0].Evidence == "" {
		t.Fatalf("teaching guide missing from draft: %#v", created.TeachingGuide)
	}
	items, err := service.ListDocker(context.Background(), teacher)
	if err != nil || len(items) != 1 {
		t.Fatalf("list docker challenges = %#v, err = %v", items, err)
	}
	if _, err := service.List(context.Background(), teacher); err != nil {
		t.Fatalf("teacher catalog list: %v", err)
	} else if len(items) == 0 {
		t.Fatalf("management list unexpectedly empty")
	}
	if _, err := service.PublishDocker(context.Background(), teacher, created.ID); err != challenge.ErrTestRequired {
		t.Fatalf("publish before verification error = %v, want ErrTestRequired", err)
	}
	testedAt := time.Now().UTC()
	if err := store.ORM.Model(&model.ChallengeRevision{}).Where("id = ?", created.RevisionID).Update("tested_at", testedAt).Error; err != nil {
		t.Fatal(err)
	}
	published, err := service.PublishDocker(context.Background(), teacher, created.ID)
	if err != nil {
		t.Fatalf("publish docker challenge: %v", err)
	}
	if !published.Published || published.Status != model.RevisionPublished {
		t.Fatalf("unexpected published view: %#v", published)
	}
	var revision model.ChallengeRevision
	if err := store.ORM.First(&revision, "id = ?", created.RevisionID).Error; err != nil {
		t.Fatal(err)
	}
	if revision.RuntimeTemplate != deploymentplan.RuntimeCustomImage || revision.Image != image || revision.ImageDigest != "sha256:0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef" {
		t.Fatalf("custom runtime contract was not persisted: %#v", revision)
	}
	var flagCount int64
	if err := store.ORM.Model(&model.ChallengeFlag{}).Where("revision_id = ?", revision.ID).Count(&flagCount).Error; err != nil {
		t.Fatal(err)
	}
	if flagCount != 0 {
		t.Fatalf("custom image flags must be per-instance, got %d stored flags", flagCount)
	}
	var guide model.ChallengeTeachingGuide
	if err := store.ORM.First(&guide, "revision_id = ?", revision.ID).Error; err != nil || !strings.Contains(guide.GuidanceSteps, "完成证据") {
		t.Fatalf("guide was not persisted as a structured route: %#v err=%v", guide, err)
	}
}

func TestDockerChallengeRejectsMutableImageTag(t *testing.T) {
	store := database.NewTestStore(t)
	teacher := database.MustCreateUser(t, store.ORM, "docker_invalid_teacher", model.RoleTeacher)
	_, err := challenge.NewService(store.ORM).CreateDocker(context.Background(), teacher, challenge.DockerChallengeInput{
		Title: "不稳定镜像", Description: "测试", Category: "web", Difficulty: "easy", Image: "nginx:latest", Port: 80, TeachingGuide: dockerGuide(),
	})
	if err != challenge.ErrInvalidInput {
		t.Fatalf("mutable tag error = %v, want ErrInvalidInput", err)
	}
}

func TestDockerChallengeDeclaresProxyMethodsPerRevision(t *testing.T) {
	store := database.NewTestStore(t)
	teacher := database.MustCreateUser(t, store.ORM, "docker_methods_teacher", model.RoleTeacher)
	service := challenge.NewService(store.ORM)
	base := challenge.DockerChallengeInput{
		Title: "REST 资源边界", Description: "验证资源更新接口的访问控制边界。", Category: "web", Difficulty: "medium",
		Image: "registry.example.com/team/rest@sha256:0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef", Port: 8080, TeachingGuide: dockerGuide(),
	}
	created, err := service.CreateDocker(context.Background(), teacher, base)
	if err != nil {
		t.Fatalf("create default methods: %v", err)
	}
	if got, want := strings.Join(created.AllowedMethods, ","), "GET,HEAD"; got != want {
		t.Fatalf("default methods = %q, want %q", got, want)
	}
	base.AllowedMethods = []string{"get", "head", "patch", "delete", "PATCH"}
	updated, err := service.UpdateDocker(context.Background(), teacher, created.ID, base)
	if err != nil {
		t.Fatalf("update REST methods: %v", err)
	}
	if got, want := strings.Join(updated.AllowedMethods, ","), "GET,HEAD,PATCH,DELETE"; got != want {
		t.Fatalf("normalized methods = %q, want %q", got, want)
	}
	base.AllowedMethods = []string{"GET", "POST"}
	if _, err := service.UpdateDocker(context.Background(), teacher, created.ID, base); err != challenge.ErrInvalidInput {
		t.Fatalf("missing HEAD error = %v, want ErrInvalidInput", err)
	}
}

func TestDockerChallengeRejectsFlagInTeachingGuide(t *testing.T) {
	store := database.NewTestStore(t)
	teacher := database.MustCreateUser(t, store.ORM, "docker_guide_flag_teacher", model.RoleTeacher)
	guide := dockerGuide()
	guide.HintStrategy = "出现 Flag 后直接把完整内容发给学生。"
	_, err := challenge.NewService(store.ORM).CreateDocker(context.Background(), teacher, challenge.DockerChallengeInput{
		Title: "路线图泄露测试", Description: "验证教学路线图不会保存答案标记。", Category: "web", Difficulty: "easy",
		Image: "registry.example.com/team/web@sha256:0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef", Port: 8080, TeachingGuide: guide,
	})
	if err != challenge.ErrInvalidInput {
		t.Fatalf("guide containing Flag error = %v, want ErrInvalidInput", err)
	}
}

func TestDockerChallengeDraftGuideCanBeCorrectedButPublishedGuideIsFrozen(t *testing.T) {
	store := database.NewTestStore(t)
	teacher := database.MustCreateUser(t, store.ORM, "docker_update_teacher", model.RoleTeacher)
	service := challenge.NewService(store.ORM)
	input := challenge.DockerChallengeInput{
		Title: "可修订的镜像题", Description: "在隔离服务内验证一个最小访问控制问题。", Category: "web", Difficulty: "easy",
		Image: "registry.example.com/team/web@sha256:0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef", Port: 8080, TeachingGuide: dockerGuide(),
	}
	created, err := service.CreateDocker(context.Background(), teacher, input)
	if err != nil {
		t.Fatalf("create docker challenge: %v", err)
	}
	invalid := input
	invalid.TeachingGuide.Steps = append([]challenge.DockerGuideStepInput(nil), input.TeachingGuide.Steps...)
	invalid.TeachingGuide.Steps[0].Evidence = "短"
	if _, err := service.UpdateDocker(context.Background(), teacher, created.ID, invalid); err != challenge.ErrInvalidInput {
		t.Fatalf("invalid teaching guide update error = %v, want ErrInvalidInput", err)
	}
	input.Title = "可修订的镜像题（已校对）"
	input.TeachingGuide.Steps = append([]challenge.DockerGuideStepInput(nil), input.TeachingGuide.Steps...)
	input.TeachingGuide.Steps[0].Evidence = "能保存正常响应的状态码和关键字段截图。"
	updated, err := service.UpdateDocker(context.Background(), teacher, created.ID, input)
	if err != nil {
		t.Fatalf("update draft: %v", err)
	}
	if updated.Title != input.Title || updated.TeachingGuide.Steps[0].Evidence != input.TeachingGuide.Steps[0].Evidence {
		t.Fatalf("draft update did not persist route map: %#v", updated)
	}
	if _, err := service.PublishDocker(context.Background(), teacher, created.ID); err != challenge.ErrTestRequired {
		t.Fatalf("edited draft must be verified again: %v", err)
	}
	if err := store.ORM.Model(&model.ChallengeRevision{}).Where("id = ?", updated.RevisionID).Update("tested_at", time.Now().UTC()).Error; err != nil {
		t.Fatal(err)
	}
	if _, err := service.PublishDocker(context.Background(), teacher, created.ID); err != nil {
		t.Fatalf("publish docker challenge: %v", err)
	}
	if _, err := service.UpdateDocker(context.Background(), teacher, created.ID, input); err != challenge.ErrConflict {
		t.Fatalf("published update error = %v, want ErrConflict", err)
	}
}
