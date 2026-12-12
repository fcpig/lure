package ai

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"lure.local/server/internal/database"
	"lure.local/server/internal/model"
)

func learningPlanWorld(t *testing.T) (*Service, model.User) {
	t.Helper()
	store := database.NewTestStore(t)
	teacher := database.MustCreateUser(t, store.ORM, "plan_teacher", model.RoleTeacher)
	student := database.MustCreateUser(t, store.ORM, "plan_student", model.RoleStudent)
	class := database.MustCreateClass(t, store.ORM, teacher.ID, "plan class", "")
	database.MustAddClassMember(t, store.ORM, class.ID, student.ID)
	challenge := database.MustCreateChallenge(t, store.ORM, teacher.ID, "plan challenge", "web")
	revision := database.MustCreateRevision(t, store.ORM, challenge.ID, teacher.ID, "flag{plan}", model.ChallengeTypeStaticAttachment)
	openAt := time.Now().Add(-time.Hour)
	training := database.MustCreateTraining(t, store.ORM, teacher.ID, class.ID, "plan training", &openAt, nil, model.TrainingPublished)
	link := database.MustAddTrainingChallenge(t, store.ORM, training.ID, revision.ID, 10, 1)
	solvedAt := time.Now().UTC()
	if err := store.ORM.Create(&model.StudentChallengeProgress{StudentID: student.ID, TrainingChallengeID: link.ID, Status: model.ProgressSolved, SolvedAt: &solvedAt}).Error; err != nil {
		t.Fatalf("create solved progress: %v", err)
	}
	if err := store.ORM.Create(&model.StudentLearningProfile{StudentID: student.ID, Summary: "学生正在学习 Web 安全基础", FocusAreasJSON: `["Web 安全"]`, GoalsJSON: `["理解输入验证"]`, PreferencesJSON: `["分步骤说明"]`, Version: 1}).Error; err != nil {
		t.Fatalf("create learning profile: %v", err)
	}
	return NewService(store.ORM, func(context.Context) (Settings, error) { return Settings{Enabled: true, Model: "test-model"}, nil }), student
}

func TestLearningPlanEvidenceUsesDeterministicStatisticsOnly(t *testing.T) {
	service, student := learningPlanWorld(t)
	evidence, err := service.buildLearningPlanEvidence(context.Background(), student.ID)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(evidence)
	if err != nil {
		t.Fatal(err)
	}
	if string(raw) == "" || evidence.LearningStatistics.SolvedCount != 1 {
		t.Fatalf("unexpected learning-plan evidence: %s", raw)
	}
}

func TestValidateLearningPlanOutputEnforcesLengthAndThreeActions(t *testing.T) {
	valid := `## 今日重点
今天聚焦 Web 输入验证。依据近期类别统计和错误提交记录，目标是能够区分数据与指令边界，并用可重复的最小实验说明参数化处理为什么有效。
## 行动清单
- 用十五分钟复习输入验证、输出编码和参数化查询三者的职责边界，并各写一句判断标准。
- 在本地编写不依赖具体题目的微型示例，对比字符串拼接与参数绑定的行为并记录结果。
- 整理今天出现的错误、修正依据和验证截图名称，形成一条可复查的学习记录。
## 复盘提醒
结束时记录一组可重复输入、实际输出和修正后的验证结果；若记录不足就明确写“记录不足”，下一次方案将据此调整。`
	if err := validateOutput(model.AIReportKindLearningPlan, valid); err != nil {
		t.Fatalf("valid learning plan rejected: %v (%d runes)", err, len([]rune(valid)))
	}
	short := "## 今日重点\n短。\n## 行动清单\n- 一\n- 二\n- 三\n## 复盘提醒\n短。"
	if err := validateOutput(model.AIReportKindLearningPlan, short); err == nil {
		t.Fatal("short learning plan accepted")
	}
}

func TestLearningPlanReusesTheSameProfileVersion(t *testing.T) {
	service, student := learningPlanWorld(t)
	report, err := service.RequestLearningPlan(context.Background(), student)
	if err != nil {
		t.Fatal(err)
	}
	if err := service.db.Model(&model.AIReport{}).Where("id = ?", report.ID).
		Updates(map[string]any{"status": model.AIReportFailed, "failure_reason": "invalid_output"}).Error; err != nil {
		t.Fatal(err)
	}
	reused, err := service.RequestLearningPlan(context.Background(), student)
	if err != nil || reused.ID != report.ID {
		t.Fatalf("same profile plan = %#v, err=%v; want reuse %s", reused, err, report.ID)
	}
}
