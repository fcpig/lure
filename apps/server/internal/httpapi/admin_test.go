package httpapi

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"lure.local/server/internal/ai"
	"lure.local/server/internal/arena"
	"lure.local/server/internal/config"
	"lure.local/server/internal/database"
	"lure.local/server/internal/instances"
	"lure.local/server/internal/model"
	"lure.local/server/internal/submission"
)

const adminTestPassword = "isolated-admin-test-only"

type rosterTestClient struct{}

func (rosterTestClient) Generate(context.Context, ai.GenerationRequest) (ai.GenerationResponse, error) {
	return ai.GenerationResponse{Content: `{"accounts":[{"username":"roster01","email":"","role":"student"}]}`}, nil
}

func adminTestRouter(t *testing.T) (*database.Store, http.Handler, *ai.Configuration) {
	t.Helper()
	store := database.NewTestStore(t)
	if err := store.EnsureAdministrator(adminTestPassword); err != nil {
		t.Fatal(err)
	}
	configuration := ai.NewConfiguration(store.ORM)
	aiService := ai.NewService(store.ORM, configuration.Settings, func(context.Context, ai.Settings) (ai.ModelClient, error) { return rosterTestClient{}, nil })
	instanceService := instances.NewService(store.ORM, arena.NewMemoryProvider(time.Hour))
	router := NewRouter(Dependencies{Database: store.SQL, ORM: store.ORM, Submissions: submission.NewService(store.ORM), AI: aiService, Instances: instanceService, AIConfiguration: configuration, BackupDir: t.TempDir(), CORSOrigins: []string{"http://localhost:3000"}, Auth: config.AuthConfig{SessionCookieName: "lure_session", SessionTTL: time.Hour}})
	return store, router, configuration
}

func TestAdminAuthorizationAndAccounts(t *testing.T) {
	store, router, _ := adminTestRouter(t)
	const demoPassword = "isolated-demo-test-only"
	if err := store.SeedDemoAccounts(demoPassword); err != nil {
		t.Fatal(err)
	}
	admin := loginAs(t, router, "lure", adminTestPassword)
	student := loginAs(t, router, "student01", demoPassword)
	teacher := loginAs(t, router, "teacher01", demoPassword)
	for _, endpoint := range []string{"GET overview", "GET accounts", "POST accounts", "PATCH accounts/status", "POST accounts/preview", "POST backup", "GET contact", "GET ai-presets", "PUT ai-presets"} {
		parts := strings.SplitN(endpoint, " ", 2)
		for _, cookie := range []*http.Cookie{nil, student, teacher} {
			res := requestJSON(t, router, parts[0], "/api/v1/admin/"+parts[1], `{}`, cookie)
			want := 403
			if cookie == nil {
				want = 401
			}
			if res.Code != want {
				t.Fatalf("%s: got %d want %d", endpoint, res.Code, want)
			}
		}
	}
	res := requestJSON(t, router, "POST", "/api/v1/admin/accounts", `{"accounts":[{"username":"new_student","email":"","role":"student"},{"username":"new_teacher","email":"nt@example.com","role":"teacher"}]}`, admin)
	if res.Code != 201 {
		t.Fatalf("create: %d %s", res.Code, res.Body.String())
	}
	var created struct {
		Items []struct {
			Username string `json:"username"`
			Password string `json:"password"`
		} `json:"items"`
	}
	if err := json.Unmarshal(res.Body.Bytes(), &created); err != nil || len(created.Items) != 2 {
		t.Fatalf("credentials: %s", res.Body.String())
	}
	if created.Items[0].Password == created.Items[1].Password || len(created.Items[0].Password) < 10 {
		t.Fatal("expected independent random passwords")
	}
	newSession := loginAs(t, router, created.Items[0].Username, created.Items[0].Password)
	var user, adminUser model.User
	store.ORM.Where("username = ?", "new_student").First(&user)
	store.ORM.Where("role = ?", model.RoleAdmin).First(&adminUser)
	res = requestJSON(t, router, "PATCH", "/api/v1/admin/accounts/status", fmt.Sprintf(`{"ids":[%q,%q],"disabled":true}`, user.ID, adminUser.ID), admin)
	if res.Code != 400 {
		t.Fatalf("admin account not protected: %d", res.Code)
	}
	if res = requestJSON(t, router, "GET", "/api/v1/auth/me", "", newSession); res.Code != 200 {
		t.Fatal("invalid mixed batch changed student")
	}
	res = requestJSON(t, router, "PATCH", "/api/v1/admin/accounts/status", fmt.Sprintf(`{"ids":[%q],"disabled":true}`, user.ID), admin)
	if res.Code != 204 {
		t.Fatalf("disable: %s", res.Body.String())
	}
	if res = requestJSON(t, router, "GET", "/api/v1/auth/me", "", newSession); res.Code != 401 {
		t.Fatal("disabled session remained valid")
	}
	var retained model.User
	if err := store.ORM.First(&retained, "id = ?", user.ID).Error; err != nil || !retained.Disabled {
		t.Fatal("disabled user not retained")
	}
	res = requestJSON(t, router, "POST", "/api/v1/admin/accounts", `{"accounts":[{"username":"should_rollback","email":"","role":"student"},{"username":"new_student","email":"","role":"student"}]}`, admin)
	if res.Code != 409 {
		t.Fatalf("duplicate: %d %s", res.Code, res.Body.String())
	}
	var count int64
	store.ORM.Model(&model.User{}).Where("username = ?", "should_rollback").Count(&count)
	if count != 0 {
		t.Fatal("partial batch committed")
	}
	for _, body := range []string{`{"accounts":[{"username":"other_admin","email":"","role":"admin"}]}`, `{"accounts":[{"username":"lure","email":"","role":"teacher"}]}`} {
		if res = requestJSON(t, router, "POST", "/api/v1/admin/accounts", body, admin); res.Code != 400 {
			t.Fatal("privileged account creation permitted")
		}
	}
	res = requestJSON(t, router, "PATCH", "/api/v1/admin/accounts/status", fmt.Sprintf(`{"ids":[%q],"disabled":false}`, user.ID), admin)
	if res.Code != 204 {
		t.Fatal("reenable failed")
	}
	if res = requestJSON(t, router, "GET", "/api/v1/auth/me", "", newSession); res.Code != 401 {
		t.Fatal("reenable resurrected session")
	}
	loginAs(t, router, created.Items[0].Username, created.Items[0].Password)
	res = requestJSON(t, router, "GET", "/api/v1/admin/accounts?q=new_", "", admin)
	if res.Code != 200 || strings.Contains(res.Body.String(), "password") {
		t.Fatalf("list leaked password: %s", res.Body.String())
	}
}

func TestAdminOverviewBackupAndSingleton(t *testing.T) {
	store, router, _ := adminTestRouter(t)
	if err := store.EnsureAdministrator(""); err != nil {
		t.Fatal(err)
	}
	if err := store.ORM.Create(&model.User{Username: "second_admin", Email: "second@admin.local", PasswordHash: "hash", Role: model.RoleAdmin}).Error; err == nil {
		t.Fatal("second administrator allowed")
	}
	admin := loginAs(t, router, "lure", adminTestPassword)
	student := database.MustCreateUser(t, store.ORM, "stats_student", model.RoleStudent)
	teacher := database.MustCreateUser(t, store.ORM, "stats_teacher", model.RoleTeacher)
	class := database.MustCreateClass(t, store.ORM, teacher.ID, "统计测试", "")
	challenge := database.MustCreateChallenge(t, store.ORM, teacher.ID, "test", "web")
	revision := database.MustCreateRevision(t, store.ORM, challenge.ID, teacher.ID, "flag{test}", model.ChallengeTypeURL)
	training := database.MustCreateTraining(t, store.ORM, teacher.ID, class.ID, "test", nil, nil, model.TrainingPublished)
	link := database.MustAddTrainingChallenge(t, store.ORM, training.ID, revision.ID, 0, 1)
	now := time.Now().UTC()
	progress := model.StudentChallengeProgress{StudentID: student.ID, TrainingChallengeID: link.ID, Status: model.ProgressSolved, SolvedAt: &now}
	if err := store.ORM.Create(&progress).Error; err != nil {
		t.Fatal(err)
	}
	if err := store.ORM.Create(&model.StudentPracticeEvidence{StudentID: student.ID, ChallengeRevisionID: revision.ID, Source: "standalone", SolvedAt: now}).Error; err != nil {
		t.Fatal(err)
	}
	res := requestJSON(t, router, "GET", "/api/v1/admin/overview", "", admin)
	if res.Code != 200 {
		t.Fatalf("overview: %d %s", res.Code, res.Body.String())
	}
	var stats struct {
		Solved       int
		Participants int
		Trend        []struct{ Solved int }
	}
	if err := json.Unmarshal(res.Body.Bytes(), &stats); err != nil {
		t.Fatal(err)
	}
	if stats.Solved != 1 || stats.Participants != 1 || len(stats.Trend) != 1 || stats.Trend[0].Solved != 1 {
		t.Fatalf("dedup or trend incorrect: %s", res.Body.String())
	}
	res = requestJSON(t, router, "PATCH", "/api/v1/admin/accounts/status", fmt.Sprintf(`{"ids":[%q],"disabled":true}`, student.ID), admin)
	if res.Code != 204 {
		t.Fatal(res.Body.String())
	}
	res = requestJSON(t, router, "GET", "/api/v1/admin/overview", "", admin)
	if err := json.Unmarshal(res.Body.Bytes(), &stats); err != nil || stats.Solved != 1 {
		t.Fatal("history lost on disable")
	}
	res = requestJSON(t, router, "POST", "/api/v1/admin/backup", "", admin)
	if res.Code != 200 || !strings.HasPrefix(res.Body.String(), "SQLite format 3") || !strings.Contains(res.Header().Get("Content-Disposition"), "attachment") {
		t.Fatalf("backup: %d %s", res.Code, res.Body.String())
	}
	path := filepath.Join(t.TempDir(), "restore.db")
	if err := os.WriteFile(path, res.Body.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
	restored, err := database.Open(config.DatabaseConfig{Driver: "sqlite", DSN: "file:" + filepath.ToSlash(path)})
	if err != nil {
		t.Fatal(err)
	}
	defer restored.Close()
	var integrity string
	if err := restored.ORM.Raw("PRAGMA integrity_check").Scan(&integrity).Error; err != nil || integrity != "ok" {
		t.Fatalf("backup integrity: %s %v", integrity, err)
	}
	var n int64
	restored.ORM.Model(&model.StudentChallengeProgress{}).Where("id = ?", progress.ID).Count(&n)
	if n != 1 {
		t.Fatal("backup missing learning history")
	}
}

func TestAdminPresetSwitchAndRosterPreview(t *testing.T) {
	t.Setenv("AI_ENABLED", "true")
	t.Setenv("AI_API_BASE_URL", "https://default.example/v1/chat/completions")
	t.Setenv("AI_API_KEY", "default-secret")
	t.Setenv("AI_MODEL", "base")
	t.Setenv("ADMIN_TEST_AI_KEY", "preset-secret")
	t.Setenv("AI_MODEL_PRESETS", `[{"id":"fast","name":"快速模型","model":"fast-model","apiBaseUrl":"https://fast.example/v1/chat/completions","apiKeyEnv":"ADMIN_TEST_AI_KEY"}]`)
	store, router, configuration := adminTestRouter(t)
	admin := loginAs(t, router, "lure", adminTestPassword)
	res := requestJSON(t, router, "GET", "/api/v1/admin/ai-presets", "", admin)
	if res.Code != 200 || strings.Contains(res.Body.String(), "secret") || strings.Contains(res.Body.String(), "ADMIN_TEST_AI_KEY") {
		t.Fatalf("preset list: %s", res.Body.String())
	}
	res = requestJSON(t, router, "PUT", "/api/v1/admin/ai-presets", `{"id":"fast"}`, admin)
	if res.Code != 200 {
		t.Fatal(res.Body.String())
	}
	settings, err := configuration.Settings(context.Background())
	if err != nil || settings.Model != "fast-model" || settings.APIKey != "preset-secret" {
		t.Fatal("switch did not take effect")
	}
	reloaded := ai.NewConfiguration(store.ORM)
	settings, err = reloaded.Settings(context.Background())
	if err != nil || settings.Model != "fast-model" {
		t.Fatal("selection not persistent")
	}
	res = requestJSON(t, router, "PUT", "/api/v1/admin/ai-presets", `{"id":"injected","apiKey":"bad"}`, admin)
	if res.Code != 400 {
		t.Fatal("unregistered configuration accepted")
	}
	res = requestJSON(t, router, "PUT", "/api/v1/admin/ai-presets", `{"id":"unknown"}`, admin)
	if res.Code != 400 {
		t.Fatal("unknown preset accepted")
	}
	settings, _ = configuration.Settings(context.Background())
	if settings.Model != "fast-model" {
		t.Fatal("invalid selection changed model")
	}
	res = requestJSON(t, router, "POST", "/api/v1/admin/accounts/preview", `{"text":"学号 roster01 学生","role":"student"}`, admin)
	if res.Code != 200 || !strings.Contains(res.Body.String(), "roster01") {
		t.Fatalf("preview: %s", res.Body.String())
	}
	var count int64
	store.ORM.Model(&model.User{}).Where("username = ?", "roster01").Count(&count)
	if count != 0 {
		t.Fatal("preview created accounts")
	}
}
