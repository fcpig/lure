package httpapi

import (
	"encoding/json"
	"fmt"
	"net/http"
	"testing"
	"time"

	"gorm.io/gorm"
	"lure.local/server/internal/ai"
	"lure.local/server/internal/config"
	"lure.local/server/internal/database"
	"lure.local/server/internal/model"
	"lure.local/server/internal/submission"
)

// newAIRouter mirrors newTestRouter but also exposes the ORM so AI tests can
// seed solved progress rows and flip the deployment-style AI settings.
func newAIRouter(t *testing.T) (http.Handler, *gorm.DB, func()) {
	t.Helper()
	dsn := fmt.Sprintf("file:%s?mode=memory&cache=shared&_pragma=foreign_keys(1)", t.Name())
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
	aiConfiguration := ai.NewConfiguration()
	aiService := ai.NewService(store.ORM, aiConfiguration.Settings)
	router := NewRouter(Dependencies{
		Database:    store.SQL,
		ORM:         store.ORM,
		Submissions: submission.NewService(store.ORM),
		AI:          aiService,
		Version:     "test",
		CORSOrigins: []string{"http://localhost:3000"},
		Auth:        config.AuthConfig{SessionCookieName: "lure_session", SessionTTL: time.Hour},
	})
	return router, store.ORM, func() {
		t.Setenv("AI_ENABLED", "true")
		t.Setenv("AI_API_BASE_URL", "https://ai.example.test/generate")
		t.Setenv("AI_API_KEY", "test-key")
		t.Setenv("AI_MODEL", "lure-test")
	}
}

func mustDemoUser(t *testing.T, db *gorm.DB, username string) model.User {
	t.Helper()
	var user model.User
	if err := db.First(&user, "username = ?", username).Error; err != nil {
		t.Fatalf("load demo user %s: %v", username, err)
	}
	return user
}

// seedSolvedProgress builds the class/training/challenge graph around the
// fixed users and returns a solved progress for student01 plus its training
// and class IDs.
func seedSolvedProgress(t *testing.T, db *gorm.DB) (progressID, classID, trainingID string) {
	t.Helper()
	teacher := mustDemoUser(t, db, "teacher01")
	student := mustDemoUser(t, db, "student01")
	class := database.MustCreateClass(t, db, teacher.ID, "AI 测试班", "")
	database.MustAddClassMember(t, db, class.ID, student.ID)
	challengeRow := database.MustCreateChallenge(t, db, teacher.ID, "题目", "web")
	revision := database.MustCreateRevision(t, db, challengeRow.ID, teacher.ID, "flag{http-test}", model.ChallengeTypeStaticAttachment)
	openAt := time.Now().Add(-time.Hour)
	training := database.MustCreateTraining(t, db, teacher.ID, class.ID, "AI 测试训练", &openAt, nil, model.TrainingPublished)
	link := database.MustAddTrainingChallenge(t, db, training.ID, revision.ID, 100, 1)
	solvedAt := time.Now().UTC()
	progress := model.StudentChallengeProgress{
		StudentID: student.ID, TrainingChallengeID: link.ID,
		Status: model.ProgressSolved, SolvedAt: &solvedAt,
	}
	if err := db.Create(&progress).Error; err != nil {
		t.Fatalf("create progress: %v", err)
	}
	return progress.ID, class.ID, training.ID
}

func TestAIRoutes_DisabledReturns503(t *testing.T) {
	router, db, _ := newAIRouter(t)
	progressID, _, _ := seedSolvedProgress(t, db)
	student := loginAs(t, router, "student01", "lure123456")

	response := requestJSON(t, router, http.MethodPost, "/api/v1/ai/reviews",
		fmt.Sprintf(`{"progressId":%q}`, progressID), student)
	if response.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want 503, body = %s", response.Code, response.Body.String())
	}
	var payload ErrorResponse
	if err := json.Unmarshal(response.Body.Bytes(), &payload); err != nil || payload.Code != "ai_disabled" {
		t.Fatalf("expected ai_disabled error, got %s", response.Body.String())
	}
	// Core training must stay reachable while AI is off.
	if health := requestJSON(t, router, http.MethodGet, "/api/v1/trainings", "", student); health.Code != http.StatusOK {
		t.Fatalf("trainings status while ai disabled = %d", health.Code)
	}
}

func TestAIChatRoute_AllowsStudentAndTeacherThroughRoleMiddleware(t *testing.T) {
	router, _, _ := newAIRouter(t)
	student := loginAs(t, router, "student01", "lure123456")
	teacher := loginAs(t, router, "teacher01", "lure123456")

	for role, session := range map[string]*http.Cookie{
		"student": student,
		"teacher": teacher,
	} {
		response := requestJSON(t, router, http.MethodPost, "/api/v1/ai/chat", `{"message":"解释一下 SQL 注入"}`, session)
		if response.Code != http.StatusServiceUnavailable {
			t.Fatalf("%s chat status = %d, want 503 from disabled AI service, body = %s", role, response.Code, response.Body.String())
		}
	}

}

func TestAIChatRoute_InvalidConfigurationReturnsDiagnosable503(t *testing.T) {
	router, _, _ := newAIRouter(t)
	t.Setenv("AI_ENABLED", "true")
	t.Setenv("AI_API_BASE_URL", "not-a-url")
	t.Setenv("AI_API_KEY", "")
	t.Setenv("AI_MODEL", "")
	student := loginAs(t, router, "student01", "lure123456")

	response := requestJSON(t, router, http.MethodPost, "/api/v1/ai/chat", `{"message":"你好"}`, student)
	if response.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want 503, body = %s", response.Code, response.Body.String())
	}
	var payload ErrorResponse
	if err := json.Unmarshal(response.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decode error: %v", err)
	}
	if payload.Code != "ai_misconfigured" || payload.Message == "" || payload.RequestID == "" {
		t.Fatalf("expected diagnosable configuration error, got %#v", payload)
	}
}

func TestAIQuestionGenerationRoute_TeacherOnly(t *testing.T) {
	router, _, _ := newAIRouter(t)
	student := loginAs(t, router, "student01", "lure123456")
	teacher := loginAs(t, router, "teacher01", "lure123456")

	response := requestJSON(t, router, http.MethodPost, "/api/v1/ai/questions/generate", `{"requirement":"生成一份 HTML 小测"}`, student)
	if response.Code != http.StatusForbidden {
		t.Fatalf("student generation status = %d, want 403, body = %s", response.Code, response.Body.String())
	}
	response = requestJSON(t, router, http.MethodPost, "/api/v1/ai/questions/generate", `{"requirement":"生成一份 HTML 小测"}`, teacher)
	var artifact struct{ Status string }
	if response.Code != http.StatusOK || json.Unmarshal(response.Body.Bytes(), &artifact) != nil || artifact.Status != "unsupported" {
		t.Fatalf("expected unsupported template, got %d: %s", response.Code, response.Body.String())
	}
}

func TestAIRoutes_ReviewLifecycleAndAuthorization(t *testing.T) {
	router, db, enableAI := newAIRouter(t)
	progressID, classID, trainingID := seedSolvedProgress(t, db)
	enableAI()
	student := loginAs(t, router, "student01", "lure123456")
	teacher := loginAs(t, router, "teacher01", "lure123456")

	created := requestJSON(t, router, http.MethodPost, "/api/v1/ai/reviews",
		fmt.Sprintf(`{"progressId":%q}`, progressID), student)
	if created.Code != http.StatusAccepted {
		t.Fatalf("create review status = %d, body = %s", created.Code, created.Body.String())
	}
	var review model.AIReport
	if err := json.Unmarshal(created.Body.Bytes(), &review); err != nil {
		t.Fatalf("decode review: %v", err)
	}
	if review.Status != model.AIReportPending || review.SubjectID != progressID {
		t.Fatalf("unexpected review: %+v", review)
	}

	if got := requestJSON(t, router, http.MethodGet, "/api/v1/ai/reports/"+review.ID, "", student); got.Code != http.StatusOK {
		t.Fatalf("owner get review status = %d", got.Code)
	}
	if got := requestJSON(t, router, http.MethodGet, "/api/v1/ai/reports/"+review.ID, "", teacher); got.Code != http.StatusForbidden {
		t.Fatalf("teacher get student review status = %d, want 403", got.Code)
	}
	list := requestJSON(t, router, http.MethodGet,
		"/api/v1/ai/reports?kind=training_review&subjectId="+progressID, "", student)
	var listed struct {
		Items []model.AIReport `json:"items"`
	}
	if err := json.Unmarshal(list.Body.Bytes(), &listed); err != nil || len(listed.Items) != 1 {
		t.Fatalf("list reviews = %s, err = %v", list.Body.String(), err)
	}

	analysis := requestJSON(t, router, http.MethodPost, "/api/v1/ai/class-analyses",
		fmt.Sprintf(`{"classId":%q,"trainingId":%q}`, classID, trainingID), teacher)
	if analysis.Code != http.StatusAccepted {
		t.Fatalf("create analysis status = %d, body = %s", analysis.Code, analysis.Body.String())
	}
	var analysisReport model.AIReport
	if err := json.Unmarshal(analysis.Body.Bytes(), &analysisReport); err != nil {
		t.Fatalf("decode analysis: %v", err)
	}
	if got := requestJSON(t, router, http.MethodGet, "/api/v1/ai/reports/"+analysisReport.ID, "", teacher); got.Code != http.StatusOK {
		t.Fatalf("owner teacher get analysis status = %d", got.Code)
	}
	if got := requestJSON(t, router, http.MethodGet, "/api/v1/ai/reports/"+analysisReport.ID, "", student); got.Code != http.StatusForbidden {
		t.Fatalf("student get analysis status = %d, want 403", got.Code)
	}
}
