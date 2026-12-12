package ai_test

import (
	"context"
	"strings"
	"testing"

	"lure.local/server/internal/ai"
	"lure.local/server/internal/database"
	"lure.local/server/internal/deploymentplan"
	"lure.local/server/internal/model"
)

func TestGenerateQuestionArtifact_UsesCurrentEnvironmentTemplates(t *testing.T) {
	store := database.NewTestStore(t)
	teacher := database.MustCreateUser(t, store.ORM, "template_teacher", model.RoleTeacher)
	service := ai.NewService(store.ORM, func(context.Context) (ai.Settings, error) { return ai.Settings{}, nil })

	for _, test := range []struct {
		requirement string
		template    string
	}{
		{"生成一道通过资料编号验证越权访问的入门动态题", "idor"},
		{"请按本节课要求生成一个 SQL 注入入门题", "sql_injection"},
		{"生成一个通过 POST 请求验证访问控制的练习", "method_bypass"},
	} {
		t.Run(test.template, func(t *testing.T) {
			artifact, err := service.GenerateQuestionArtifact(context.Background(), teacher, ai.QuestionGenerationInput{Requirement: test.requirement})
			if err != nil {
				t.Fatalf("generate question: %v", err)
			}
			if artifact.Status != "generated" || artifact.FileName != "scenario.json" || artifact.Language != "json" || artifact.Deployment == nil || artifact.Deployment.RuntimeTemplate != deploymentplan.RuntimeBasicWeb || !strings.Contains(artifact.Content, `"template":"`+test.template+`"`) {
				t.Fatalf("unexpected artifact: %#v", artifact)
			}
		})
	}
}

func TestGenerateQuestionArtifact_ReturnsTemplateCoverageMessage(t *testing.T) {
	store := database.NewTestStore(t)
	teacher := database.MustCreateUser(t, store.ORM, "unsupported_teacher", model.RoleTeacher)
	service := ai.NewService(store.ORM, func(context.Context) (ai.Settings, error) { return ai.Settings{}, nil })

	artifact, err := service.GenerateQuestionArtifact(context.Background(), teacher, ai.QuestionGenerationInput{Requirement: "生成一道 XSS 入门题"})
	if err != nil {
		t.Fatalf("generate unsupported question: %v", err)
	}
	if artifact.Status != "unsupported" || artifact.Message != "该考点题目暂无环境模板，暂时无法生成，正在完善中..." {
		t.Fatalf("unexpected unsupported response: %#v", artifact)
	}
}

func TestGenerateQuestionArtifact_RejectsStudent(t *testing.T) {
	store := database.NewTestStore(t)
	student := database.MustCreateUser(t, store.ORM, "template_student", model.RoleStudent)
	service := ai.NewService(store.ORM, func(context.Context) (ai.Settings, error) { return ai.Settings{}, nil })

	if _, err := service.GenerateQuestionArtifact(context.Background(), student, ai.QuestionGenerationInput{Requirement: "生成 SQL 注入入门题"}); err != ai.ErrForbidden {
		t.Fatalf("student generation error = %v, want forbidden", err)
	}
}
