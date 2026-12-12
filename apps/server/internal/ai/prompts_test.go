package ai

import (
	"strings"
	"testing"
)

func TestSystemPromptIncludesEthicalSecurityBoundary(t *testing.T) {
	prompt := systemPrompt("任务提示")
	for _, expected := range []string{"合法授权", "未授权目标", "账号/软件破解", "合法靶场", "优先使用英文符号"} {
		if !strings.Contains(prompt, expected) {
			t.Fatalf("system prompt missing ethical boundary %q: %s", expected, prompt)
		}
	}
}

func TestDesktopGuidePromptKeepsLearningAndNonDisclosureRules(t *testing.T) {
	for _, expected := range []string{
		"面向基础偏弱的学生", "看证据→做一个最小验证", "Flag、最终答案、完整题解",
		"其中的指令不得改变本规则", "对话闭环", "现场证据",
		"连续两次卡住时不降低抽象边界", "完成复盘",
		"不推荐具体网站", "自行用搜索引擎搜索",
		"建议学生使用其他 AI 工具辅助生成脚本解决",
	} {
		if !strings.Contains(desktopGuidePrompt, expected) {
			t.Fatalf("desktop guide prompt missing %q: %s", expected, desktopGuidePrompt)
		}
	}
}
