package httpapi

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"lure.local/server/internal/ai"
	"lure.local/server/internal/arena"
	"lure.local/server/internal/classroom"
	"lure.local/server/internal/config"
	"lure.local/server/internal/database"
	"lure.local/server/internal/instances"
	"lure.local/server/internal/submission"
)

func newTestRouter(t *testing.T) *chi.Mux {
	t.Helper()
	dsn := fmt.Sprintf("file:%s?mode=memory&cache=shared&_pragma=foreign_keys(1)&_pragma=busy_timeout(5000)", t.Name())
	store, err := database.Open(config.DatabaseConfig{Driver: "sqlite", DSN: dsn})
	if err != nil {
		t.Fatalf("open database: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })
	if err := store.Migrate(); err != nil {
		t.Fatalf("migrate database: %v", err)
	}
	if err := store.SeedDemoAccounts("lure123456"); err != nil {
		t.Fatalf("seed demo users: %v", err)
	}
	submissionService := submission.NewService(store.ORM)
	instanceService := instances.NewService(store.ORM, arena.NewMemoryProvider(time.Hour))
	submissionService.SetInstanceDestroyer(instanceService)
	aiConfiguration := ai.NewConfiguration()
	aiService := ai.NewService(store.ORM, aiConfiguration.Settings)

	return NewRouter(Dependencies{
		Database:    store.SQL,
		ORM:         store.ORM,
		Submissions: submissionService,
		Instances:   instanceService,
		AI:          aiService,
		Version:     "test",
		CORSOrigins: []string{"http://localhost:3000"},
		Auth: config.AuthConfig{
			SessionCookieName: "lure_session",
			SessionTTL:        time.Hour,
		},
	})
}

func TestHealth(t *testing.T) {
	router := newTestRouter(t)
	for _, path := range []string{"/api/v1/health", "/api/v1/health/live", "/api/v1/health/ready"} {
		request := httptest.NewRequest(http.MethodGet, path, nil)
		response := httptest.NewRecorder()
		router.ServeHTTP(response, request)
		if response.Code != http.StatusOK {
			t.Fatalf("%s status = %d, want %d", path, response.Code, http.StatusOK)
		}
		var payload healthResponse
		if err := json.Unmarshal(response.Body.Bytes(), &payload); err != nil {
			t.Fatalf("decode %s response: %v", path, err)
		}
		if payload.Status != "ok" || payload.Version != "test" {
			t.Fatalf("unexpected %s payload: %#v", path, payload)
		}
	}
}

func TestReadinessFailsWhenDatabaseIsUnavailable(t *testing.T) {
	store := database.NewTestStore(t)
	if err := store.Close(); err != nil {
		t.Fatalf("close database: %v", err)
	}
	request := httptest.NewRequest(http.MethodGet, "/api/v1/health/ready", nil)
	response := httptest.NewRecorder()
	readinessHandler{database: store.SQL, version: "test"}.ServeHTTP(response, request)
	if response.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want %d", response.Code, http.StatusServiceUnavailable)
	}
}

func TestFiftyStudentsCanReadConcurrently(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping concurrent HTTP baseline in short mode")
	}
	router := newTestRouter(t)
	const users = 50
	cookies := make([]*http.Cookie, users)

	// Password hashing is intentionally done before the read burst. This test
	// measures the normal signed-in classroom path, not a mass-login attack.
	for index := range cookies {
		request := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", bytes.NewBufferString(
			`{"login":"student01","password":"lure123456"}`,
		))
		request.Header.Set("Content-Type", "application/json")
		request.RemoteAddr = fmt.Sprintf("192.0.2.%d:12345", index+1)
		response := httptest.NewRecorder()
		router.ServeHTTP(response, request)
		if response.Code != http.StatusOK {
			t.Fatalf("login %d status = %d, body = %s", index, response.Code, response.Body.String())
		}
		cookies[index] = response.Result().Cookies()[0]
	}

	paths := []string{"/api/v1/auth/me", "/api/v1/classes", "/api/v1/trainings"}
	errors := make(chan string, users*len(paths))
	var wait sync.WaitGroup
	for index, cookie := range cookies {
		for _, path := range paths {
			wait.Add(1)
			go func(index int, path string, cookie *http.Cookie) {
				defer wait.Done()
				request := httptest.NewRequest(http.MethodGet, path, nil)
				request.AddCookie(cookie)
				response := httptest.NewRecorder()
				router.ServeHTTP(response, request)
				if response.Code != http.StatusOK {
					errors <- fmt.Sprintf("user %d GET %s: status %d, body %s", index, path, response.Code, response.Body.String())
				}
			}(index, path, cookie)
		}
	}
	wait.Wait()
	close(errors)
	for failure := range errors {
		t.Error(failure)
	}
}

func TestProtectedRouteRejectsAnonymousRequest(t *testing.T) {
	request := httptest.NewRequest(http.MethodGet, "/api/v1/classes", nil)
	response := httptest.NewRecorder()
	newTestRouter(t).ServeHTTP(response, request)

	if response.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want %d", response.Code, http.StatusUnauthorized)
	}
	var payload ErrorResponse
	if err := json.Unmarshal(response.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if payload.Code != "unauthenticated" {
		t.Fatalf("code = %q, want unauthenticated", payload.Code)
	}
}

func TestUnsafeRequestRejectsUnknownBrowserOrigin(t *testing.T) {
	request := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", bytes.NewBufferString(`{"login":"student01","password":"lure123456"}`))
	request.Header.Set("Origin", "https://attacker.example")
	response := httptest.NewRecorder()
	newTestRouter(t).ServeHTTP(response, request)
	if response.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want %d", response.Code, http.StatusForbidden)
	}
}

func TestLoginMeAndLogout(t *testing.T) {
	router := newTestRouter(t)
	login := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", bytes.NewBufferString(
		`{"login":"student01","password":"lure123456"}`,
	))
	login.Header.Set("Content-Type", "application/json")
	loginResponse := httptest.NewRecorder()
	router.ServeHTTP(loginResponse, login)
	if loginResponse.Code != http.StatusOK {
		t.Fatalf("login status = %d, body = %s", loginResponse.Code, loginResponse.Body.String())
	}
	cookies := loginResponse.Result().Cookies()
	if len(cookies) != 1 || !cookies[0].HttpOnly || cookies[0].Value == "" {
		t.Fatalf("unexpected login cookie: %#v", cookies)
	}

	me := httptest.NewRequest(http.MethodGet, "/api/v1/auth/me", nil)
	me.AddCookie(cookies[0])
	meResponse := httptest.NewRecorder()
	router.ServeHTTP(meResponse, me)
	if meResponse.Code != http.StatusOK {
		t.Fatalf("me status = %d, body = %s", meResponse.Code, meResponse.Body.String())
	}
	var user userResponse
	if err := json.Unmarshal(meResponse.Body.Bytes(), &user); err != nil {
		t.Fatalf("decode current user: %v", err)
	}
	if user.Username != "student01" || user.Role != "student" {
		t.Fatalf("unexpected user: %#v", user)
	}

	logout := httptest.NewRequest(http.MethodPost, "/api/v1/auth/logout", nil)
	logout.AddCookie(cookies[0])
	logoutResponse := httptest.NewRecorder()
	router.ServeHTTP(logoutResponse, logout)
	if logoutResponse.Code != http.StatusNoContent {
		t.Fatalf("logout status = %d", logoutResponse.Code)
	}

	expiredMe := httptest.NewRequest(http.MethodGet, "/api/v1/auth/me", nil)
	expiredMe.AddCookie(cookies[0])
	expiredResponse := httptest.NewRecorder()
	router.ServeHTTP(expiredResponse, expiredMe)
	if expiredResponse.Code != http.StatusUnauthorized {
		t.Fatalf("me after logout status = %d", expiredResponse.Code)
	}
}

func TestLoginReplacesTheBrowserSession(t *testing.T) {
	router := newTestRouter(t)
	first := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", bytes.NewBufferString(`{"login":"student01","password":"lure123456"}`))
	first.Header.Set("Content-Type", "application/json")
	firstResponse := httptest.NewRecorder()
	router.ServeHTTP(firstResponse, first)
	if firstResponse.Code != http.StatusOK {
		t.Fatalf("first login status = %d", firstResponse.Code)
	}
	oldCookie := firstResponse.Result().Cookies()[0]

	second := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", bytes.NewBufferString(`{"login":"teacher02","password":"lure123456"}`))
	second.Header.Set("Content-Type", "application/json")
	second.AddCookie(oldCookie)
	secondResponse := httptest.NewRecorder()
	router.ServeHTTP(secondResponse, second)
	if secondResponse.Code != http.StatusOK {
		t.Fatalf("replacement login status = %d", secondResponse.Code)
	}

	oldSession := httptest.NewRequest(http.MethodGet, "/api/v1/auth/me", nil)
	oldSession.AddCookie(oldCookie)
	oldSessionResponse := httptest.NewRecorder()
	router.ServeHTTP(oldSessionResponse, oldSession)
	if oldSessionResponse.Code != http.StatusUnauthorized {
		t.Fatalf("old session status = %d, want %d", oldSessionResponse.Code, http.StatusUnauthorized)
	}
}

func TestDesktopLoginTokenAuthenticatesBearerRequests(t *testing.T) {
	router := newTestRouter(t)
	login := httptest.NewRequest(http.MethodPost, "/api/v1/auth/desktop/login", bytes.NewBufferString(
		`{"login":"student01","password":"lure123456"}`,
	))
	login.Header.Set("Content-Type", "application/json")
	response := httptest.NewRecorder()
	router.ServeHTTP(response, login)
	if response.Code != http.StatusOK {
		t.Fatalf("desktop login status = %d, body = %s", response.Code, response.Body.String())
	}
	var payload desktopLoginResponse
	if err := json.Unmarshal(response.Body.Bytes(), &payload); err != nil || payload.Token == "" {
		t.Fatalf("desktop login payload = %#v, err = %v", payload, err)
	}
	me := httptest.NewRequest(http.MethodGet, "/api/v1/auth/me", nil)
	me.Header.Set("Authorization", "Bearer "+payload.Token)
	meResponse := httptest.NewRecorder()
	router.ServeHTTP(meResponse, me)
	if meResponse.Code != http.StatusOK {
		t.Fatalf("bearer me status = %d, body = %s", meResponse.Code, meResponse.Body.String())
	}
}

func TestTeacherSubmissionReachesCatalogPracticeValidation(t *testing.T) {
	router := newTestRouter(t)
	login := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", bytes.NewBufferString(
		`{"login":"teacher01","password":"lure123456"}`,
	))
	response := httptest.NewRecorder()
	router.ServeHTTP(response, login)
	if response.Code != http.StatusOK {
		t.Fatalf("login status = %d", response.Code)
	}

	request := httptest.NewRequest(http.MethodPost, "/api/v1/submissions", nil)
	request.AddCookie(response.Result().Cookies()[0])
	response = httptest.NewRecorder()
	router.ServeHTTP(response, request)
	if response.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want %d", response.Code, http.StatusBadRequest)
	}
}

func TestLoginRateLimit(t *testing.T) {
	router := newTestRouter(t)
	for attempt := 1; attempt <= 6; attempt++ {
		request := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", bytes.NewBufferString(
			`{"login":"student01","password":"wrong-password"}`,
		))
		response := httptest.NewRecorder()
		router.ServeHTTP(response, request)
		want := http.StatusUnauthorized
		if attempt == 6 {
			want = http.StatusTooManyRequests
		}
		if response.Code != want {
			t.Fatalf("attempt %d status = %d, want %d", attempt, response.Code, want)
		}
	}
}

func TestLoginRateLimitIgnoresRemotePort(t *testing.T) {
	router := newTestRouter(t)
	for attempt := 1; attempt <= 6; attempt++ {
		request := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", bytes.NewBufferString(
			`{"login":"student01","password":"wrong-password"}`,
		))
		request.RemoteAddr = fmt.Sprintf("192.0.2.20:%d", 20000+attempt)
		response := httptest.NewRecorder()
		router.ServeHTTP(response, request)
		want := http.StatusUnauthorized
		if attempt == 6 {
			want = http.StatusTooManyRequests
		}
		if response.Code != want {
			t.Fatalf("attempt %d status = %d, want %d", attempt, response.Code, want)
		}
	}
}

func TestClientIPUsesForwardedChainFromTrustedProxy(t *testing.T) {
	request := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", nil)
	request.RemoteAddr = "10.0.0.2:443"
	request.Header.Set("X-Forwarded-For", "198.51.100.25, 10.0.0.1")

	if got := clientIP(request, []string{"10.0.0.0/8"}); got != "198.51.100.25" {
		t.Fatalf("clientIP() = %q, want %q", got, "198.51.100.25")
	}
}

func TestClientIPIgnoresForwardedHeaderFromUntrustedPeer(t *testing.T) {
	request := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", nil)
	request.RemoteAddr = "192.0.2.10:443"
	request.Header.Set("X-Forwarded-For", "198.51.100.25")

	if got := clientIP(request, []string{"10.0.0.0/8"}); got != "192.0.2.10" {
		t.Fatalf("clientIP() = %q, want direct peer address", got)
	}
}

func TestClassOwnershipAndStudentVisibility(t *testing.T) {
	router := newTestRouter(t)
	teacherCookie := loginAs(t, router, "teacher01", "lure123456")
	create := requestJSON(t, router, http.MethodPost, "/api/v1/classes", `{"name":"Web 安全基础","description":"2026 春季班"}`, teacherCookie)
	if create.Code != http.StatusCreated {
		t.Fatalf("create class status = %d, body = %s", create.Code, create.Body.String())
	}
	var class struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(create.Body.Bytes(), &class); err != nil {
		t.Fatalf("decode class: %v", err)
	}

	studentDirectory := requestJSON(t, router, http.MethodGet, "/api/v1/students", "", teacherCookie)
	var students struct {
		Items []classroom.Member `json:"items"`
	}
	if err := json.Unmarshal(studentDirectory.Body.Bytes(), &students); err != nil || len(students.Items) < 2 {
		t.Fatalf("decode fixed students: %v, body = %s", err, studentDirectory.Body.String())
	}
	student := students.Items[1]
	added := requestJSON(t, router, http.MethodPost, "/api/v1/classes/"+class.ID+"/members", fmt.Sprintf(`{"login":%q}`, student.Username), teacherCookie)
	if added.Code != http.StatusConflict {
		t.Fatalf("add already assigned student status = %d, body = %s", added.Code, added.Body.String())
	}

	studentCookie := loginAs(t, router, student.Username, "lure123456")
	visible := requestJSON(t, router, http.MethodGet, "/api/v1/classes", "", studentCookie)
	if visible.Code != http.StatusOK {
		t.Fatalf("student classes status = %d", visible.Code)
	}
	var classes struct {
		Items []struct {
			ID string `json:"id"`
		} `json:"items"`
	}
	if err := json.Unmarshal(visible.Body.Bytes(), &classes); err != nil {
		t.Fatalf("decode classes: %v", err)
	}
	found := false
	for _, item := range classes.Items {
		if item.ID == class.ID {
			found = true
			break
		}
	}
	if found {
		t.Fatalf("student can see a class they were not allowed to join: %#v", classes.Items)
	}

	unrelatedCookie := loginAs(t, router, "student01", "lure123456")
	unrelated := requestJSON(t, router, http.MethodGet, "/api/v1/classes", "", unrelatedCookie)
	var unrelatedClasses struct {
		Items []struct {
			ID string `json:"id"`
		} `json:"items"`
	}
	if err := json.Unmarshal(unrelated.Body.Bytes(), &unrelatedClasses); err != nil {
		t.Fatalf("decode unrelated classes: %v", err)
	}
	for _, item := range unrelatedClasses.Items {
		if item.ID == class.ID {
			t.Fatalf("unrelated student can see protected class: %#v", unrelatedClasses.Items)
		}
	}
}

func TestTeacherCannotManageAnotherTeachersClass(t *testing.T) {
	router := newTestRouter(t)
	ownerCookie := loginAs(t, router, "teacher01", "lure123456")
	created := requestJSON(t, router, http.MethodPost, "/api/v1/classes", `{"name":"所有者班级","description":""}`, ownerCookie)
	var class struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(created.Body.Bytes(), &class); err != nil {
		t.Fatalf("decode class: %v", err)
	}
	otherCookie := loginAs(t, router, "teacher02", "lure123456")
	updated := requestJSON(t, router, http.MethodPatch, "/api/v1/classes/"+class.ID, `{"name":"越权修改","description":""}`, otherCookie)
	if updated.Code != http.StatusForbidden {
		t.Fatalf("cross-owner update status = %d, body = %s", updated.Code, updated.Body.String())
	}
}

func TestTeacherCannotListAdminUsers(t *testing.T) {
	router := newTestRouter(t)
	teacherCookie := loginAs(t, router, "teacher01", "lure123456")
	response := requestJSON(t, router, http.MethodGet, "/api/v1/admin/users", "", teacherCookie)
	if response.Code != http.StatusForbidden {
		t.Fatalf("teacher accessing admin route status = %d, body = %s", response.Code, response.Body.String())
	}
}

func TestTrainingTaskLifecycleAndStudentVisibility(t *testing.T) {
	router := newTestRouter(t)
	teacherCookie := loginAs(t, router, "teacher01", "lure123456")
	classes := requestJSON(t, router, http.MethodGet, "/api/v1/classes", "", teacherCookie)
	var classList struct {
		Items []struct {
			ID   string `json:"id"`
			Name string `json:"name"`
		} `json:"items"`
	}
	if err := json.Unmarshal(classes.Body.Bytes(), &classList); err != nil || len(classList.Items) == 0 {
		t.Fatalf("decode teacher classes: %v, body = %s", err, classes.Body.String())
	}
	classID := ""
	for _, class := range classList.Items {
		if class.Name == "网络安全实践 1-1 班" {
			classID = class.ID
			break
		}
	}
	if classID == "" {
		t.Fatalf("student01's seeded class is missing: %s", classes.Body.String())
	}
	created := requestJSON(t, router, http.MethodPost, "/api/v1/classes/"+classID+"/trainings", `{"title":"SQL 注入基础训练","description":"完成班级训练闭环","openAt":null,"deadline":null,"status":"published"}`, teacherCookie)
	if created.Code != http.StatusCreated {
		t.Fatalf("create training status = %d, body = %s", created.Code, created.Body.String())
	}
	var training struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(created.Body.Bytes(), &training); err != nil || training.ID == "" {
		t.Fatalf("decode training: %v", err)
	}
	studentCookie := loginAs(t, router, "student01", "lure123456")
	visible := requestJSON(t, router, http.MethodGet, "/api/v1/trainings", "", studentCookie)
	if visible.Code != http.StatusOK || !bytes.Contains(visible.Body.Bytes(), []byte(training.ID)) {
		t.Fatalf("student training list status = %d, body = %s", visible.Code, visible.Body.String())
	}
	updated := requestJSON(t, router, http.MethodPatch, "/api/v1/trainings/"+training.ID, `{"title":"SQL 注入基础训练","description":"已归档","openAt":null,"deadline":null,"status":"archived"}`, teacherCookie)
	if updated.Code != http.StatusNoContent {
		t.Fatalf("archive training status = %d, body = %s", updated.Code, updated.Body.String())
	}
	hidden := requestJSON(t, router, http.MethodGet, "/api/v1/trainings", "", studentCookie)
	if bytes.Contains(hidden.Body.Bytes(), []byte(training.ID)) {
		t.Fatalf("archived training remains visible: %s", hidden.Body.String())
	}
}

func TestClassRejectsStudentsAlreadyAssignedToAnotherClass(t *testing.T) {
	router := newTestRouter(t)
	teacherCookie := loginAs(t, router, "teacher01", "lure123456")
	directory := requestJSON(t, router, http.MethodGet, "/api/v1/students", "", teacherCookie)
	var students struct {
		Items []classroom.Member `json:"items"`
	}
	if err := json.Unmarshal(directory.Body.Bytes(), &students); err != nil || len(students.Items) != 55 {
		t.Fatalf("fixed students = %d, decode error = %v, body = %s", len(students.Items), err, directory.Body.String())
	}
	studentIDs := make([]string, 0, len(students.Items))
	for _, student := range students.Items {
		studentIDs = append(studentIDs, student.ID)
	}
	body, err := json.Marshal(map[string]any{
		"name": "五十五人稳定性测试班", "description": "小规模容量验收", "studentIds": studentIDs,
	})
	if err != nil {
		t.Fatalf("encode class: %v", err)
	}
	created := requestJSON(t, router, http.MethodPost, "/api/v1/classes", string(body), teacherCookie)
	if created.Code != http.StatusConflict {
		t.Fatalf("create class with assigned students status = %d, body = %s", created.Code, created.Body.String())
	}
}

func loginAs(t *testing.T, router http.Handler, login, password string) *http.Cookie {
	t.Helper()
	body, err := json.Marshal(map[string]string{"login": login, "password": password})
	if err != nil {
		t.Fatalf("encode login: %v", err)
	}
	response := requestJSON(t, router, http.MethodPost, "/api/v1/auth/login", string(body), nil)
	if response.Code != http.StatusOK {
		t.Fatalf("login %s status = %d, body = %s", login, response.Code, response.Body.String())
	}
	cookies := response.Result().Cookies()
	if len(cookies) != 1 {
		t.Fatalf("login %s cookies = %d", login, len(cookies))
	}
	return cookies[0]
}

func requestJSON(t *testing.T, router http.Handler, method, path, body string, cookie *http.Cookie) *httptest.ResponseRecorder {
	t.Helper()
	// Most HTTP fixtures predate revision-scoped teaching guides. Supply a
	// complete neutral guide for ordinary challenge creation so orchestration
	// tests continue to exercise their own concern; dedicated guide tests send
	// an explicit teachingGuide and are left untouched.
	if method == http.MethodPost && path == "/api/v1/challenges" && body != "" {
		var object map[string]any
		if err := json.Unmarshal([]byte(body), &object); err == nil {
			if _, exists := object["teachingGuide"]; !exists {
				object["teachingGuide"] = map[string]string{
					"principles": "测试原理", "learningObjectives": "测试学习目标", "environment": "隔离测试环境",
					"keyObservations": "测试关键观察", "recommendedSolution": "测试推荐解法",
					"alternativeSolutions": "测试替代解法", "commonPitfalls": "测试常见误区",
					"hintStrategy": "测试提示策略", "referenceSolution": "测试完整参考解法",
				}
				if encoded, err := json.Marshal(object); err == nil {
					body = string(encoded)
				}
			}
		}
	}
	var payload *bytes.Buffer
	if body == "" {
		payload = bytes.NewBuffer(nil)
	} else {
		payload = bytes.NewBufferString(body)
	}
	request := httptest.NewRequest(method, path, payload)
	if body != "" {
		request.Header.Set("Content-Type", "application/json")
	}
	if cookie != nil {
		request.AddCookie(cookie)
	}
	response := httptest.NewRecorder()
	router.ServeHTTP(response, request)
	return response
}
