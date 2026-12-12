package ai

import (
	_ "embed"
	"fmt"
	"regexp"
	"strings"

	"lure.local/server/internal/model"
)

// Prompt templates are versioned files: editing behavior means adding a new
// version file and bumping the constant, never rewriting an existing version,
// so persisted promptVersion values stay meaningful.
const (
	PromptVersionReview        = "review_v1"
	PromptVersionClassAnalysis = "class_analysis_v1"
	PromptVersionLearningPlan  = "learning_plan_v3"
)

//go:embed prompts/review_v1.md
var reviewPromptV1 string

//go:embed prompts/class_analysis_v1.md
var classAnalysisPromptV1 string

//go:embed prompts/learning_plan_v3.md
var learningPlanPromptV3 string

//go:embed prompts/base_v3.md
var basePromptV3 string

func systemPrompt(taskPrompt string) string {
	return strings.TrimSpace(basePromptV3) + "\n\n" + strings.TrimSpace(taskPrompt)
}

// outputByteLimit rejects runaway generations before they reach storage.
const outputByteLimit = 16 << 10

var actionItemPattern = regexp.MustCompile(`^\s*(?:[-*]|\d+[.、])\s+\S`)

var requiredSections = map[string][]string{
	model.AIReportKindTrainingReview: {
		"## 训练过程还原",
		"## 主要卡点与知识缺口",
		"## 漏洞原理与防御",
		"## 提示效果",
		"## 下一步学习建议",
	},
	model.AIReportKindClassAnalysis: {
		"## 总体概况",
		"## 共性薄弱点",
		"## 题目难度反馈",
		"## 教学建议",
	},
	model.AIReportKindLearningPlan: {
		"## 今日重点",
		"## 行动清单",
		"## 复盘提醒",
	},
}

func promptFor(kind string) (prompt, version string, err error) {
	switch kind {
	case model.AIReportKindTrainingReview:
		return systemPrompt(reviewPromptV1), PromptVersionReview, nil
	case model.AIReportKindClassAnalysis:
		return systemPrompt(classAnalysisPromptV1), PromptVersionClassAnalysis, nil
	case model.AIReportKindLearningPlan:
		return systemPrompt(learningPlanPromptV3), PromptVersionLearningPlan, nil
	default:
		return "", "", fmt.Errorf("unknown ai report kind %q", kind)
	}
}

func userPayload(kind string, inputJSON []byte) string {
	label := "训练记录"
	if kind == model.AIReportKindClassAnalysis {
		label = "班级聚合统计"
	} else if kind == model.AIReportKindLearningPlan {
		label = "个性化学习证据"
	}
	return fmt.Sprintf("以下是本次分析的确定性%s JSON，请只依据它生成报告：\n```json\n%s\n```", label, inputJSON)
}

// validateOutput enforces the structural contract promised by the prompt.
func validateOutput(kind, content string) error {
	trimmed := strings.TrimSpace(content)
	if trimmed == "" {
		return fmt.Errorf("empty model output")
	}
	if len(trimmed) > outputByteLimit {
		return fmt.Errorf("model output exceeds %d bytes", outputByteLimit)
	}
	expected := requiredSections[kind]
	actual := make([]string, 0, len(expected))
	for _, line := range strings.Split(trimmed, "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "## ") {
			actual = append(actual, line)
		}
	}
	if len(actual) != len(expected) {
		return fmt.Errorf("model output has %d level-two sections, want %d", len(actual), len(expected))
	}
	for index := range expected {
		if actual[index] != expected[index] {
			return fmt.Errorf("model output section %d is %q, want %q", index+1, actual[index], expected[index])
		}
	}
	if kind == model.AIReportKindLearningPlan {
		runes := len([]rune(trimmed))
		if runes < 180 || runes > 320 {
			return fmt.Errorf("learning plan length is %d characters, want 180 to 320", runes)
		}
		start := strings.Index(trimmed, "## 行动清单")
		end := strings.Index(trimmed, "## 复盘提醒")
		items := 0
		if start >= 0 && end > start {
			for _, line := range strings.Split(trimmed[start+len("## 行动清单"):end], "\n") {
				if actionItemPattern.MatchString(line) {
					items++
				}
			}
		}
		if items != 3 {
			return fmt.Errorf("learning plan action count is %d, want 3", items)
		}
	}
	return nil
}
