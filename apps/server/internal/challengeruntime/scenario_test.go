package challengeruntime

import "testing"

func TestNormalizeAcceptsAuditedTemplates(t *testing.T) {
	raw := `{"schemaVersion":"1.0","template":"idor","title":"隔壁工位的资料","background":"员工资料台用于查看本人资料。","task":"观察正常编号并验证服务端是否检查资料归属。","hint":"先比较两个相邻演示编号的响应。","visibleLabel":"演示访客","hiddenLabel":"内部审计员"}`
	normalized, scenario, err := Normalize(raw)
	if err != nil || normalized == "" || scenario.Template != TemplateIDOR {
		t.Fatalf("normalize scenario: normalized=%q scenario=%#v err=%v", normalized, scenario, err)
	}
}

func TestNormalizeRejectsExecutableOrFlagContent(t *testing.T) {
	tests := []string{
		`{"schemaVersion":"1.0","template":"command_injection","title":"标题","background":"背景","task":"任务","hint":"提示","visibleLabel":"普通","hiddenLabel":"隐藏"}`,
		`{"schemaVersion":"1.0","template":"idor","title":"标题","background":"<script>alert(1)</script>","task":"任务","hint":"提示","visibleLabel":"普通","hiddenLabel":"隐藏"}`,
		`{"schemaVersion":"1.0","template":"idor","title":"标题","background":"背景","task":"任务","hint":"flag{bad}","visibleLabel":"普通","hiddenLabel":"隐藏"}`,
		`{"schemaVersion":"1.0","template":"idor","title":"标题","background":"背景","task":"任务","hint":"提示","visibleLabel":"普通","hiddenLabel":"隐藏","image":"evil"}`,
	}
	for _, raw := range tests {
		if _, _, err := Normalize(raw); err == nil {
			t.Fatalf("unsafe scenario accepted: %s", raw)
		}
	}
}
