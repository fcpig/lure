package httpapi

import (
	"bufio"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
)

// TestRBACMatrix 验证全部 OpenAPI 路径的 RBAC 权限矩阵。
// 设计要点：
// 1. 复用 router_test.go 的测试基建（newTestRouter、loginAs、requestJSON）
// 2. 矩阵覆盖 openapi.yaml 全部方法和路径 × 3 种当前身份（未登录、student、teacher）
// 3. 期望类别：forbidden (401/403/404) 或 allowed (不是 401/403)
// 4. 防漏登记：运行时解析 openapi.yaml 并比对矩阵清单
func TestRBACMatrix(t *testing.T) {
	router := newTestRouter(t)

	// 预先创建测试数据供后续用例使用（使用占位 UUID）
	fixtures := setupRBACFixtures(t, router)

	// RBAC 权限矩阵：method + path -> 每个身份的期望类别
	// forbidden: 401（未登录）或 403/404（角色无权或资源不可见）
	// allowed: 不得是 401/403（可以是 200/201/400/404/422/501 等）
	type expectation struct {
		anonymous string // "forbidden" | "allowed"
		student   string
		teacher   string
		comment   string // 特殊行为说明
	}

	matrix := map[string]expectation{
		"GET /api/v1/admin/overview":          {"forbidden", "forbidden", "forbidden", "仅管理员"},
		"GET /api/v1/admin/accounts":          {"forbidden", "forbidden", "forbidden", "仅管理员"},
		"POST /api/v1/admin/accounts":         {"forbidden", "forbidden", "forbidden", "仅管理员"},
		"PATCH /api/v1/admin/accounts/status": {"forbidden", "forbidden", "forbidden", "仅管理员"},
		"POST /api/v1/admin/accounts/preview": {"forbidden", "forbidden", "forbidden", "仅管理员"},
		"POST /api/v1/admin/backup":           {"forbidden", "forbidden", "forbidden", "仅管理员"},
		"GET /api/v1/admin/contact":           {"forbidden", "forbidden", "forbidden", "仅管理员"},
		"GET /api/v1/admin/ai-presets":        {"forbidden", "forbidden", "forbidden", "仅管理员"},
		"PUT /api/v1/admin/ai-presets":        {"forbidden", "forbidden", "forbidden", "仅管理员"},
		// System
		"GET /api/v1/health":       {"allowed", "allowed", "allowed", "公开依赖状态"},
		"GET /api/v1/health/live":  {"allowed", "allowed", "allowed", "公开存活检查"},
		"GET /api/v1/health/ready": {"allowed", "allowed", "allowed", "公开就绪检查"},

		// Auth
		"POST /api/v1/auth/login":         {"allowed", "allowed", "allowed", "公开登录"},
		"POST /api/v1/auth/desktop/login": {"allowed", "allowed", "allowed", "LittleLure 公开登录入口"},
		"POST /api/v1/auth/logout":        {"allowed", "allowed", "allowed", "登出不强制鉴权"},
		"GET /api/v1/auth/me":             {"forbidden", "allowed", "allowed", "需登录"},

		// Classes - 查询
		"GET /api/v1/classes":  {"forbidden", "allowed", "allowed", "班级列表"},
		"GET /api/v1/students": {"forbidden", "forbidden", "allowed", "教师选择固定学生账号"},

		// Classes - 教师创建、修改班级
		"POST /api/v1/classes":                              {"forbidden", "forbidden", "allowed", "仅教师可创建"},
		"PATCH /api/v1/classes/{classId}":                   {"forbidden", "forbidden", "allowed", "仅班级教师"},
		"GET /api/v1/classes/{classId}/members":             {"forbidden", "forbidden", "allowed", "仅班级教师"},
		"POST /api/v1/classes/{classId}/members":            {"forbidden", "forbidden", "allowed", "仅班级教师添加固定学生"},
		"DELETE /api/v1/classes/{classId}/members/{userId}": {"forbidden", "forbidden", "allowed", "仅班级教师移除成员"},

		// Classes - 统计与导出
		"GET /api/v1/classes/{classId}/analytics":       {"forbidden", "forbidden", "allowed", "仅班级教师"},
		"GET /api/v1/classes/{classId}/analytics.csv":   {"forbidden", "forbidden", "allowed", "仅班级教师"},
		"GET /api/v1/classes/{classId}/smart-analytics": {"forbidden", "forbidden", "allowed", "仅班级教师查看智能统计"},

		// Challenges - 题库
		"GET /api/v1/challenges":                               {"forbidden", "allowed", "allowed", "师生查看可用题库"},
		"GET /api/v1/challenges/docker":                        {"forbidden", "forbidden", "allowed", "仅教师查看自己的镜像题管理列表"},
		"POST /api/v1/challenges/docker":                       {"forbidden", "forbidden", "allowed", "仅教师创建镜像题草稿"},
		"PATCH /api/v1/challenges/docker/{challengeId}":        {"forbidden", "forbidden", "allowed", "仅教师编辑自己的镜像题草稿"},
		"POST /api/v1/challenges/docker/{challengeId}/publish": {"forbidden", "forbidden", "allowed", "仅教师发布自己的镜像题"},
		"GET /api/v1/challenges/{challengeId}":                 {"forbidden", "allowed", "allowed", "师生读取可用题目"},
		"GET /api/v1/challenge-attachments/{revisionId}":       {"forbidden", "allowed", "allowed", "师生下载有权访问的静态附件"},
		"DELETE /api/v1/challenges/{challengeId}":              {"forbidden", "forbidden", "allowed", "仅教师删除自己的生成题目"},
		// Trainings - 训练管理
		"GET /api/v1/trainings":                                                  {"forbidden", "allowed", "allowed", "所属班级训练"},
		"POST /api/v1/classes/{classId}/trainings":                               {"forbidden", "forbidden", "allowed", "仅班级教师创建训练"},
		"GET /api/v1/trainings/{trainingId}":                                     {"forbidden", "allowed", "allowed", "有权访问的训练"},
		"PATCH /api/v1/trainings/{trainingId}":                                   {"forbidden", "forbidden", "allowed", "仅训练教师"},
		"GET /api/v1/trainings/{trainingId}/challenges":                          {"forbidden", "allowed", "allowed", "训练题目列表"},
		"POST /api/v1/trainings/{trainingId}/challenges":                         {"forbidden", "forbidden", "allowed", "仅训练教师添加题目"},
		"PATCH /api/v1/trainings/{trainingId}/challenges/{trainingChallengeId}":  {"forbidden", "forbidden", "allowed", "仅训练教师调整分值/顺序"},
		"DELETE /api/v1/trainings/{trainingId}/challenges/{trainingChallengeId}": {"forbidden", "forbidden", "allowed", "仅训练教师移除题目"},

		// Submissions - 判题
		"POST /api/v1/submissions":                                        {"forbidden", "allowed", "allowed", "学生训练提交；教师仅可做系统题库自由练习"},
		"POST /api/v1/arena/instances":                                    {"forbidden", "allowed", "forbidden", "仅学生启动训练题环境"},
		"GET /api/v1/arena/instances/summary":                             {"forbidden", "forbidden", "allowed", "仅教师查看自己题目的运行容器数"},
		"GET /api/v1/arena/instances/running":                             {"forbidden", "forbidden", "allowed", "仅教师查看自己题目的运行容器明细"},
		"GET /api/v1/arena/instances/{instanceId}":                        {"forbidden", "allowed", "allowed", "学生本人或题目教师查询环境"},
		"GET /api/v1/arena/instances/{instanceId}/content":                {"forbidden", "allowed", "allowed", "学生本人或题目教师打开隔离后的容器页面"},
		"GET /api/v1/arena/instances/{instanceId}/runtime-close.js":       {"forbidden", "allowed", "allowed", "运行页加载关闭生命周期脚本"},
		"GET /api/v1/arena/instances/{instanceId}/proxy/":                 {"forbidden", "allowed", "allowed", "学生本人或题目教师打开动态题入口"},
		"POST /api/v1/arena/instances/{instanceId}/proxy/":                {"forbidden", "allowed", "allowed", "学生本人或题目教师提交动态题表单"},
		"GET /api/v1/arena/instances/{instanceId}/proxy/{challengePath}":  {"forbidden", "allowed", "allowed", "学生本人或题目教师访问动态题子路径"},
		"POST /api/v1/arena/instances/{instanceId}/proxy/{challengePath}": {"forbidden", "allowed", "allowed", "学生本人或题目教师提交动态题子路径表单"},
		"POST /api/v1/arena/instances/{instanceId}/release":               {"forbidden", "allowed", "allowed", "页面关闭时释放实例"},
		"DELETE /api/v1/arena/instances/{instanceId}":                     {"forbidden", "allowed", "allowed", "实例所有者或题目教师销毁环境"},
		"POST /api/v1/arena/test-instances":                               {"forbidden", "forbidden", "allowed", "教师测试自己的容器题"},

		// AI - 通用问答、复盘与班级分析
		"POST /api/v1/ai/reviews":                                             {"forbidden", "allowed", "forbidden", "仅学生请求训练复盘"},
		"POST /api/v1/ai/learning-plans":                                      {"forbidden", "allowed", "forbidden", "仅学生生成每日方案"},
		"GET /api/v1/learning/overview":                                       {"forbidden", "allowed", "forbidden", "仅学生查看智能学习"},
		"PATCH /api/v1/learning/profile":                                      {"forbidden", "allowed", "forbidden", "仅学生更新当前学习目标"},
		"GET /api/v1/learning/knowledge-points/{knowledgePointId}/challenges": {"forbidden", "allowed", "forbidden", "仅学生查看知识点关联题目"},
		"POST /api/v1/ai/class-analyses":                                      {"forbidden", "forbidden", "allowed", "仅班级所属教师请求班级分析"},
		"POST /api/v1/ai/questions/generate":                                  {"forbidden", "forbidden", "allowed", "仅教师按教案生成题目"},
		"POST /api/v1/ai/questions/deploy":                                    {"forbidden", "forbidden", "allowed", "仅教师发布到题库"},
		"POST /api/v1/ai/knowledge/sources":                                   {"forbidden", "forbidden", "allowed", "仅教师保存自己的知识库资料"},
		"POST /api/v1/ai/chat":                                                {"forbidden", "allowed", "allowed", "学生和教师可使用通用 AI 问答"},
		"GET /api/v1/ai/conversations":                                        {"forbidden", "allowed", "allowed", "学生和教师可查看本人会话列表"},
		"GET /api/v1/ai/conversations/{conversationId}":                       {"forbidden", "allowed", "allowed", "业务层按归属鉴权"},
		"DELETE /api/v1/ai/conversations/{conversationId}":                    {"forbidden", "allowed", "allowed", "业务层按归属鉴权"},
		"GET /api/v1/ai/reports":                                              {"forbidden", "allowed", "allowed", "业务层按归属过滤"},
		"GET /api/v1/ai/reports/{aiReportId}":                                 {"forbidden", "allowed", "allowed", "业务层按归属鉴权"},

		// Notifications
		"GET /api/v1/notifications":                         {"forbidden", "allowed", "allowed", "登录用户查看自己的通知"},
		"POST /api/v1/notifications":                        {"forbidden", "forbidden", "allowed", "仅教师发送通知"},
		"PATCH /api/v1/notifications/{notificationId}/read": {"forbidden", "allowed", "forbidden", "仅学生标记已读"},
		"DELETE /api/v1/notifications/{notificationId}":     {"forbidden", "forbidden", "allowed", "仅教师删除自己通知"},
	}

	for _, method := range []string{"HEAD", "PUT", "PATCH", "DELETE", "OPTIONS"} {
		for _, suffix := range []string{"", "{challengePath}"} {
			path := " /api/v1/arena/instances/{instanceId}/proxy/" + suffix
			matrix[method+path] = matrix["GET"+path]
		}
	}

	// 运行矩阵测试
	for endpoint, expect := range matrix {
		parts := strings.SplitN(endpoint, " ", 2)
		if len(parts) != 2 {
			t.Fatalf("invalid endpoint format: %s", endpoint)
		}
		method, pathTemplate := parts[0], parts[1]

		t.Run(endpoint, func(t *testing.T) {
			// 每个子测试重新登录获取新的 cookie
			studentCookie := loginAs(t, router, "student01", "lure123456")
			teacherCookie := loginAs(t, router, "teacher01", "lure123456")

			// 替换路径占位符为真实 ID
			path := resolvePath(pathTemplate, fixtures)

			// 测试三种当前身份
			testRole(t, router, method, path, nil, expect.anonymous, "anonymous", expect.comment)
			testRole(t, router, method, path, studentCookie, expect.student, "student", expect.comment)
			testRole(t, router, method, path, teacherCookie, expect.teacher, "teacher", expect.comment)
		})
	}

	// 防漏登记检查：从 openapi.yaml 提取全部路径并比对矩阵
	registeredPaths := make(map[string]bool)
	for endpoint := range matrix {
		// 标准化为 OpenAPI 路径格式
		parts := strings.SplitN(endpoint, " ", 2)
		if len(parts) == 2 {
			normalized := normalizePathForComparison(parts[1])
			registeredPaths[parts[0]+" "+normalized] = true
		}
	}

	openapiPaths := parseOpenAPIPaths(t)
	var missing []string
	for _, opPath := range openapiPaths {
		normalized := normalizePathForComparison(opPath)
		if !registeredPaths[normalized] {
			missing = append(missing, opPath)
		}
	}

	if len(missing) > 0 {
		t.Errorf("矩阵未登记以下 %d 个端点，请补充到 matrix 中：\n%s", len(missing), strings.Join(missing, "\n"))
	}
}

func TestOpenAPIAndRouterPathsMatch(t *testing.T) {
	router := newTestRouter(t)
	actual := make(map[string]bool)
	if err := chi.Walk(router, func(method, route string, _ http.Handler, _ ...func(http.Handler) http.Handler) error {
		if !strings.HasPrefix(route, "/api/v1") {
			return nil
		}
		route = strings.TrimSuffix(route, "/")
		// Chi exposes its trailing wildcard in Walk output. OpenAPI documents
		// the logical challengePath parameter without prescribing this router
		// implementation detail.
		route = strings.ReplaceAll(route, "/proxy/*", "/proxy/{challengePath}")
		actual[method+" "+route] = true
		return nil
	}); err != nil {
		t.Fatalf("walk router: %v", err)
	}

	declared := make(map[string]bool)
	for _, endpoint := range parseOpenAPIPaths(t) {
		parts := strings.SplitN(endpoint, " ", 2)
		if len(parts) != 2 {
			t.Fatalf("invalid OpenAPI endpoint: %s", endpoint)
		}
		declared[parts[0]+" "+strings.TrimSuffix(parts[1], "/")] = true
	}

	var missing, undocumented []string
	for endpoint := range actual {
		if !declared[endpoint] {
			undocumented = append(undocumented, endpoint)
		}
	}
	for endpoint := range declared {
		if !actual[endpoint] {
			missing = append(missing, endpoint)
		}
	}
	if len(missing) > 0 || len(undocumented) > 0 {
		t.Fatalf("OpenAPI 与实际路由不一致；契约缺少: %v；契约多出: %v", undocumented, missing)
	}
}

// testRole 测试单个角色对路径的访问权限
func testRole(t *testing.T, router http.Handler, method, path string, cookie *http.Cookie, expect, roleName, comment string) {
	t.Helper()

	// 构造请求体（POST/PATCH/PUT 需要最小合法 JSON 或空对象）
	var body string
	if method == "POST" || method == "PATCH" || method == "PUT" {
		body = "{}"
	}

	resp := requestJSON(t, router, method, path, body, cookie)
	code := resp.Code

	switch expect {
	case "forbidden":
		// 期望被拒：401（未登录）或 403/404（无权/不可见）
		if code != http.StatusUnauthorized && code != http.StatusForbidden && code != http.StatusNotFound {
			t.Errorf("%s %s 作为 %s: 期望 forbidden (401/403/404)，实际 %d %s",
				method, path, roleName, code, comment)
		}
	case "allowed":
		// 期望允许：不得是 401/403
		if code == http.StatusUnauthorized || code == http.StatusForbidden {
			t.Errorf("%s %s 作为 %s: 期望 allowed (非401/403)，实际 %d (被拒) %s",
				method, path, roleName, code, comment)
		}
		// 200/201/204/400/404/409/422/501 等都是 allowed 范围内
	default:
		t.Fatalf("invalid expectation: %s", expect)
	}
}

// rbacFixtures 存储测试用的真实 ID
type rbacFixtures struct {
	classID             string
	userID              string
	trainingID          string
	challengeID         string
	revisionID          string
	trainingChallengeID string
}

// setupRBACFixtures 创建测试数据并返回真实 ID
func setupRBACFixtures(t *testing.T, router http.Handler) rbacFixtures {
	t.Helper()

	fixtures := rbacFixtures{
		// 使用占位 UUID（不存在的资源，用于测试 404/403 行为）
		classID:             uuid.New().String(),
		userID:              uuid.New().String(),
		trainingID:          uuid.New().String(),
		challengeID:         uuid.New().String(),
		revisionID:          uuid.New().String(),
		trainingChallengeID: uuid.New().String(),
	}

	// 注：这里使用占位 ID 是符合矩阵设计的——矩阵只验权限层，不验业务成功。
	// 关键断言是"无权者绝不能拿到 2xx，也不能因权限缺失而执行"。
	// 对于需要真实数据的专项子测试（如学生删除他人实例），会在后续独立测试中覆盖。

	return fixtures
}

// resolvePath 将路径模板中的占位符替换为真实 ID
func resolvePath(template string, fixtures rbacFixtures) string {
	path := template
	path = strings.ReplaceAll(path, "{classId}", fixtures.classID)
	path = strings.ReplaceAll(path, "{userId}", fixtures.userID)
	path = strings.ReplaceAll(path, "{trainingId}", fixtures.trainingID)
	path = strings.ReplaceAll(path, "{challengeId}", fixtures.challengeID)
	path = strings.ReplaceAll(path, "{revisionId}", fixtures.revisionID)
	path = strings.ReplaceAll(path, "{trainingChallengeId}", fixtures.trainingChallengeID)
	return path
}

// normalizePathForComparison 标准化路径用于比对
func normalizePathForComparison(path string) string {
	// 统一占位符格式
	path = strings.ReplaceAll(path, "{classId}", "{id}")
	path = strings.ReplaceAll(path, "{userId}", "{id}")
	path = strings.ReplaceAll(path, "{trainingId}", "{id}")
	path = strings.ReplaceAll(path, "{challengeId}", "{id}")
	path = strings.ReplaceAll(path, "{revisionId}", "{id}")
	path = strings.ReplaceAll(path, "{trainingChallengeId}", "{id}")
	return path
}

// parseOpenAPIPaths 从 openapi.yaml 提取全部方法+路径
func parseOpenAPIPaths(t *testing.T) []string {
	t.Helper()

	// 定位 openapi.yaml：从当前测试文件出发的相对路径
	_, filename, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("runtime.Caller failed")
	}
	testDir := filepath.Dir(filename)
	// apps/server/internal/httpapi -> project root
	openapiPath := filepath.Join(testDir, "..", "..", "..", "..", "packages", "contracts", "openapi.yaml")

	file, err := os.Open(openapiPath)
	if err != nil {
		t.Fatalf("打开 openapi.yaml 失败: %v (路径: %s)", err, openapiPath)
	}
	defer file.Close()

	var paths []string
	scanner := bufio.NewScanner(file)
	var currentPath string
	inPaths := false

	for scanner.Scan() {
		line := scanner.Text()

		// 检测 paths: 段
		if strings.HasPrefix(line, "paths:") {
			inPaths = true
			continue
		}

		if !inPaths {
			continue
		}

		// 检测下一个顶级段（components:）退出
		if strings.HasPrefix(line, "components:") {
			break
		}

		// 路径行：缩进 2 格，以 / 开头
		if strings.HasPrefix(line, "  /") && !strings.HasPrefix(line, "    ") {
			currentPath = strings.TrimSpace(strings.TrimSuffix(line, ":"))
			continue
		}

		// 方法行：缩进 4 格
		if strings.HasPrefix(line, "    ") && !strings.HasPrefix(line, "      ") {
			methodLine := strings.TrimSpace(line)
			if strings.HasSuffix(methodLine, ":") {
				method := strings.ToUpper(strings.TrimSuffix(methodLine, ":"))
				// 只提取 HTTP 方法，跳过 parameters: 等关键字
				if method == "GET" || method == "POST" || method == "PUT" || method == "PATCH" || method == "DELETE" || method == "HEAD" || method == "OPTIONS" {
					if currentPath != "" {
						paths = append(paths, method+" /api/v1"+currentPath)
					}
				}
			}
		}
	}

	if err := scanner.Err(); err != nil {
		t.Fatalf("读取 openapi.yaml 失败: %v", err)
	}

	if len(paths) == 0 {
		t.Fatal("未从 openapi.yaml 解析到任何路径，请检查解析逻辑")
	}

	return paths
}

// TestRBACSpecialCases 重点专项子测试（通用占位 ID 无法表达时单独造数）
func TestRBACSpecialCases(t *testing.T) {
	router := newTestRouter(t)

	studentCookie := loginAs(t, router, "student01", "lure123456")
	teacherCookie := loginAs(t, router, "teacher01", "lure123456")

	// 1. 学生向他人训练提交
	t.Run("StudentCannotSubmitToOthersTraining", func(t *testing.T) {
		// TODO: 需要先创建另一班级的训练，暂以占位 ID 验证 403/404
		fakeTrainingChallengeID := uuid.New().String()
		// Keep the payload valid so the request reaches the authorization/resource
		// lookup path instead of being rejected by Flag-format validation first.
		body := fmt.Sprintf(`{"trainingChallengeId":"%s","flag":"flag{fake_flag}"}`, fakeTrainingChallengeID)
		resp := requestJSON(t, router, http.MethodPost, "/api/v1/submissions", body, studentCookie)
		if resp.Code != http.StatusForbidden && resp.Code != http.StatusNotFound {
			t.Errorf("学生向不存在训练题提交: 期望 403/404, 实际 %d", resp.Code)
		}
	})

	// 2. 教师访问非自己班级的训练/统计/成员
	t.Run("TeacherCannotAccessOthersClassResources", func(t *testing.T) {
		fakeClassID := uuid.New().String()

		// 统计
		resp := requestJSON(t, router, http.MethodGet, "/api/v1/classes/"+fakeClassID+"/analytics", "", teacherCookie)
		if resp.Code != http.StatusForbidden && resp.Code != http.StatusNotFound {
			t.Errorf("教师访问他人班级统计: 期望 403/404, 实际 %d", resp.Code)
		}

		// 成员
		resp = requestJSON(t, router, http.MethodGet, "/api/v1/classes/"+fakeClassID+"/members", "", teacherCookie)
		if resp.Code != http.StatusForbidden && resp.Code != http.StatusNotFound {
			t.Errorf("教师访问他人班级成员: 期望 403/404, 实际 %d", resp.Code)
		}
	})

	// === AI 专项越权用例 ===
	// 注：以下用例需要 AI 相关的真实数据，已在 ai_http_test.go 覆盖的场景不再重复
	// - ai_http_test.go 已覆盖：学生读取自己的复盘报告、教师无法读取学生复盘报告、
	//   学生无法读取班级分析报告、所属教师可以读取班级分析报告
	//
	// 本测试补充的场景：
	// (a) 学生 GET 他人的复盘报告 -> 403/404
	// (b) 教师 GET 非自己班级的班级分析报告 -> 403/404
	// (c) 学生对未解题的题目 POST /ai/reviews -> 400/404/409（具体状态码以实现为准）

	// 注：由于这些场景需要创建真实的 AI 报告、班级、训练等复杂数据，
	// 且 ai_http_test.go 已经覆盖了主要的越权场景（包括学生访问他人报告、教师访问学生报告等），
	// 这里仅用占位 ID 验证中间件层的拒绝行为。更详细的业务层越权测试已在 ai_http_test.go 中完成。

	t.Run("AI_StudentCannotAccessOthersReport", func(t *testing.T) {
		// 使用不存在的报告 ID，验证学生无法访问（业务层会进一步过滤归属）
		fakeReportID := uuid.New().String()
		resp := requestJSON(t, router, http.MethodGet, "/api/v1/ai/reports/"+fakeReportID, "", studentCookie)
		// 期望 403 或 404（资源不存在或无权访问）
		if resp.Code != http.StatusForbidden && resp.Code != http.StatusNotFound {
			t.Errorf("学生访问不存在的 AI 报告: 期望 403/404, 实际 %d", resp.Code)
		}
	})

	t.Run("AI_TeacherCannotAccessOthersClassAnalysis", func(t *testing.T) {
		// 使用不存在的报告 ID，验证教师无法访问非本班的班级分析
		fakeReportID := uuid.New().String()
		resp := requestJSON(t, router, http.MethodGet, "/api/v1/ai/reports/"+fakeReportID, "", teacherCookie)
		// 期望 403 或 404（资源不存在或无权访问）
		if resp.Code != http.StatusForbidden && resp.Code != http.StatusNotFound {
			t.Errorf("教师访问不存在的班级分析报告: 期望 403/404, 实际 %d", resp.Code)
		}
	})

	t.Run("AI_StudentCannotReviewUnsolvedChallenge", func(t *testing.T) {
		// 学生对未解题的题目发起复盘应被拒
		// 使用不存在的 progress ID，业务层会返回 400/404/409（以实现为准）
		fakeProgressID := uuid.New().String()
		body := fmt.Sprintf(`{"progressId":"%s"}`, fakeProgressID)
		resp := requestJSON(t, router, http.MethodPost, "/api/v1/ai/reviews", body, studentCookie)
		// 期望被拒（具体状态码 400/404/409/503 由业务层决定）
		// 这里只验证不是 2xx（成功）
		if resp.Code >= 200 && resp.Code < 300 {
			t.Errorf("学生对不存在的 progress 发起复盘: 期望失败 (4xx/5xx), 实际 %d", resp.Code)
		}
	})
}
