package ai

import (
	"context"
	"encoding/json"
	"path"
	"strings"

	"lure.local/server/internal/audit"
	"lure.local/server/internal/challengeruntime"
	"lure.local/server/internal/deploymentplan"
	"lure.local/server/internal/model"
)

// The generator fills only the audited text fields of existing runtime images.
// It never creates executable challenge code.
const questionGenerationUnavailable = "该考点题目暂无环境模板，暂时无法生成，正在完善中..."

const (
	quickExampleIDOR         = "生成一道通过资料编号验证越权访问的入门动态题"
	quickExampleSQLI         = "生成一道通过检索框验证 SQL 注入的入门动态题"
	quickExampleMethodBypass = "生成一道通过请求方法验证访问控制的入门动态题"
)

type QuestionGenerationInput struct {
	Requirement string
}

// QuestionSource is retained on deployment receipts for already-published
// teacher materials. New fixed-template generation does not read source files.
type QuestionSource struct {
	Name   string `json:"name"`
	Origin string `json:"origin"`
}

type questionGenerationPromptSource struct {
	Name    string `json:"name"`
	Origin  string `json:"origin"`
	Excerpt string `json:"excerpt"`
}

type QuestionArtifact struct {
	Status     string               `json:"status"`
	Message    string               `json:"message,omitempty"`
	Title      string               `json:"title,omitempty"`
	FileName   string               `json:"fileName,omitempty"`
	Language   string               `json:"language,omitempty"`
	Summary    string               `json:"summary,omitempty"`
	Content    string               `json:"content,omitempty"`
	Sources    []QuestionSource     `json:"sources,omitempty"`
	Deployment *deploymentplan.Plan `json:"deployment,omitempty"`
}

// GenerateQuestionArtifact matches a teacher's wording to a current fixed
// environment template. This remains usable without an external AI provider.
func (service *Service) GenerateQuestionArtifact(ctx context.Context, actor model.User, input QuestionGenerationInput) (QuestionArtifact, error) {
	if actor.Role != model.RoleTeacher {
		return QuestionArtifact{}, ErrForbidden
	}
	requirement := strings.TrimSpace(input.Requirement)
	if requirement == "" || len([]rune(requirement)) > chatMaxMessageRunes {
		return QuestionArtifact{}, ErrInvalidInput
	}
	artifact := templateQuestionArtifact(requirement)
	if err := audit.Record(ctx, service.db, &actor.ID, "ai.question_generate", "question_artifact", actor.ID, artifact.Status); err != nil {
		return QuestionArtifact{}, err
	}
	return artifact, nil
}

type templateQuestion struct {
	template                                                          string
	title, summary, background, task, hint, visibleLabel, hiddenLabel string
	keywords                                                          []string
}

var templateQuestions = []templateQuestion{
	{
		template: challengeruntime.TemplateIDOR, title: "资料编号越权访问", summary: "基于固定越权访问环境模板的入门练习，建议 10 分钟。",
		background: "资料系统中的普通用户只应查看自己的资料。", task: "验证修改资料编号后，服务端是否仍返回另一条受保护资料。", hint: "观察页面中对象编号与访问边界的关系。", visibleLabel: "我的练习资料", hiddenLabel: "部门内部资料",
		keywords: []string{"越权", "idor", "资料编号", "对象编号", "水平权限"},
	},
	{
		template: challengeruntime.TemplateSQLInjection, title: "检索框 SQL 注入", summary: "基于固定 SQL 注入环境模板的入门练习，建议 10 分钟。",
		background: "资料检索页本应只展示已公开的记录。", task: "验证输入是否会改变查询条件，并观察是否出现受保护记录。", hint: "比较正常检索与异常输入后页面的变化。", visibleLabel: "公开培训记录", hiddenLabel: "内部审阅记录",
		keywords: []string{"sql", "注入", "检索框", "查询条件", "数据库注入"},
	},
	{
		template: challengeruntime.TemplateMethodBypass, title: "请求方法访问控制", summary: "基于固定 HTTP 方法绕过环境模板的入门练习，建议 10 分钟。",
		background: "发布系统应只向已授权访问者返回未发布备注。", task: "验证服务是否只依据请求方法而忽略了真实访问权限。", hint: "关注页面交互与请求方法之间的对应关系。", visibleLabel: "公开发布说明", hiddenLabel: "未发布审核备注",
		keywords: []string{"请求方法", "http 方法", "method", "get", "post", "方法绕过"},
	},
	{
		template: challengeruntime.TemplateWeakPassword, title: "管理员弱口令", summary: "基于固定弱口令环境模板的入门练习，建议 10 分钟。",
		background: "管理后台不应使用容易猜测的密码。", task: "验证管理员账号是否使用了常见弱口令。", hint: "先观察登录表单中已经提供的公开信息。", visibleLabel: "管理员登录", hiddenLabel: "内部管理备注",
		keywords: []string{"弱口令", "弱密码", "密码强度"},
	},
	{
		template: challengeruntime.TemplateDebugDisclosure, title: "调试状态泄露", summary: "基于固定调试信息泄露环境模板的入门练习，建议 10 分钟。",
		background: "生产服务不应向普通访问者公开调试状态。", task: "验证诊断入口是否泄露了内部信息。", hint: "从首页公开的运维入口开始观察。", visibleLabel: "运行状态", hiddenLabel: "内部诊断备注",
		keywords: []string{"调试", "debug", "诊断信息", "错误信息泄露"},
	},
	{
		template: challengeruntime.TemplateBackupDisclosure, title: "备份文件泄露", summary: "基于固定备份文件泄露环境模板的入门练习，建议 10 分钟。",
		background: "下载服务应限制内部备份文件的访问。", task: "验证下载参数是否能访问不应公开的备份文件。", hint: "比较公开说明与下载服务对文件的处理方式。", visibleLabel: "公开说明", hiddenLabel: "内部备份备注",
		keywords: []string{"备份", "backup", "文件泄露", "下载泄露"},
	},
	{
		template: challengeruntime.TemplateOverlayBypass, title: "前端遮罩绕过", summary: "基于固定前端遮罩环境模板的入门练习，建议 10 分钟。",
		background: "页面遮罩不能替代服务端访问控制。", task: "验证页面中的遮罩层是否真正保护了受限内容。", hint: "区分页面展示限制与服务端权限校验。", visibleLabel: "公开页面内容", hiddenLabel: "受限页面内容",
		keywords: []string{"遮罩", "overlay", "前端绕过", "前端权限"},
	},
}

func templateQuestionArtifact(requirement string) QuestionArtifact {
	lowerRequirement := strings.ToLower(requirement)
	for _, question := range templateQuestions {
		for _, keyword := range question.keywords {
			if !strings.Contains(lowerRequirement, keyword) {
				continue
			}
			content, err := json.Marshal(challengeruntime.Scenario{
				SchemaVersion: challengeruntime.SchemaVersion, Template: question.template, Title: question.title,
				Background: question.background, Task: question.task, Hint: question.hint,
				VisibleLabel: question.visibleLabel, HiddenLabel: question.hiddenLabel,
			})
			if err != nil {
				return unsupportedQuestionArtifact()
			}
			plan := deploymentplan.Normalize(deploymentplan.Suggestion{
				Difficulty: deploymentplan.DifficultyEasy, AccessMode: deploymentplan.AccessPrivate, RuntimeTemplate: deploymentplan.RuntimeBasicWeb,
			})
			return QuestionArtifact{Status: "generated", Title: question.title, FileName: challengeruntime.FileName, Language: "json", Summary: question.summary, Content: string(content), Deployment: &plan}
		}
	}
	return unsupportedQuestionArtifact()
}

// parseQuestionArtifact also validates browser-supplied deployment input. Only
// a normalized scenario for the fixed Python runtime may be published.
func parseQuestionArtifact(raw string) (QuestionArtifact, bool) {
	var artifact QuestionArtifact
	if json.Unmarshal([]byte(strings.TrimSpace(raw)), &artifact) != nil || artifact.Status != "generated" {
		return QuestionArtifact{}, false
	}
	artifact.Title = strings.TrimSpace(artifact.Title)
	artifact.Summary = strings.TrimSpace(artifact.Summary)
	artifact.Content = strings.TrimSpace(artifact.Content)
	artifact.FileName = path.Base(strings.ReplaceAll(strings.TrimSpace(artifact.FileName), "\\", "/"))
	if artifact.Title == "" || artifact.Summary == "" || artifact.FileName != challengeruntime.FileName || artifact.Language != "json" || artifact.Deployment == nil {
		return QuestionArtifact{}, false
	}
	normalized, scenario, err := challengeruntime.Normalize(artifact.Content)
	if err != nil || scenario.Title != artifact.Title || artifact.Deployment.RuntimeTemplate != deploymentplan.RuntimeBasicWeb {
		return QuestionArtifact{}, false
	}
	plan := deploymentplan.Normalize(deploymentplan.Suggestion{Difficulty: artifact.Deployment.Difficulty, AccessMode: deploymentplan.AccessPrivate, RuntimeTemplate: deploymentplan.RuntimeBasicWeb})
	if plan.Difficulty == deploymentplan.DifficultyHard {
		return QuestionArtifact{}, false
	}
	artifact.Content, artifact.Deployment, artifact.Message = normalized, &plan, ""
	return artifact, true
}

func unsupportedQuestionArtifact() QuestionArtifact {
	return QuestionArtifact{Status: "unsupported", Message: questionGenerationUnavailable}
}
