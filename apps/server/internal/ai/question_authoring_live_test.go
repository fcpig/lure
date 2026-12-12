package ai_test

import (
	"context"
	"encoding/base64"
	"os"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"k8s.io/client-go/tools/clientcmd"
	"lure.local/server/internal/ai"
	"lure.local/server/internal/arena"
	"lure.local/server/internal/database"
	"lure.local/server/internal/deploymentplan"
	"lure.local/server/internal/instances"
	"lure.local/server/internal/model"
	"lure.local/server/internal/submission"
)

func liveKubeconfig(t *testing.T) ([]byte, string) {
	t.Helper()
	var kubeconfigData []byte
	var err error
	if kubeconfigPath := strings.TrimSpace(os.Getenv("LURE_LIVE_KUBECONFIG")); kubeconfigPath != "" {
		kubeconfigData, err = os.ReadFile(kubeconfigPath)
	} else if encoded := strings.TrimSpace(os.Getenv("ARENA_KUBECONFIG_B64")); encoded != "" {
		kubeconfigData, err = base64.StdEncoding.DecodeString(encoded)
	} else {
		t.Fatal("LURE_LIVE_KUBECONFIG or ARENA_KUBECONFIG_B64 is required")
	}
	if err != nil {
		t.Fatalf("load kubeconfig: %v", err)
	}
	rawConfig, err := clientcmd.Load(kubeconfigData)
	if err != nil {
		t.Fatalf("parse kubeconfig: %v", err)
	}
	loading := clientcmd.NewDefaultClientConfig(*rawConfig, &clientcmd.ConfigOverrides{})
	namespace, _, err := loading.Namespace()
	if err != nil {
		t.Fatalf("read current namespace: %v", err)
	}
	return kubeconfigData, namespace
}

// TestQuestionAuthoringLiveSealosLoop is the opt-in production-shaped smoke
// test. It starts at the teacher publication service, launches a real Sealos
// Pod through the student service, reads the page through the Service proxy,
// submits the generated Flag, and verifies that the solved instance is reaped.
func TestQuestionAuthoringLiveSealosLoop(t *testing.T) {
	if os.Getenv("LURE_LIVE_DEPLOYMENT_SMOKE") != "1" {
		t.Skip("set LURE_LIVE_DEPLOYMENT_SMOKE=1 to run the real Sealos authoring loop")
	}
	kubeconfigData, namespace := liveKubeconfig(t)
	provider, err := arena.NewKubernetesProvider(arena.KubernetesOptions{
		KubeconfigData: kubeconfigData,
		Namespace:      namespace,
		DeploymentID:   "live-test",
		StartupTimeout: 90 * time.Second,
	})
	if err != nil {
		t.Fatalf("create Sealos provider: %v", err)
	}

	store := database.NewTestStore(t)
	teacher := database.MustCreateUser(t, store.ORM, "live_loop_teacher", model.RoleTeacher)
	student := database.MustCreateUser(t, store.ORM, "live_loop_student", model.RoleStudent)
	authoring := ai.NewService(store.ORM, func(context.Context) (ai.Settings, error) { return ai.Settings{}, nil })
	plan := deploymentplan.Normalize(deploymentplan.Suggestion{Difficulty: deploymentplan.DifficultyEasy, RuntimeTemplate: deploymentplan.RuntimeBasicWeb})
	deployed, err := authoring.DeployQuestion(context.Background(), teacher, ai.QuestionDeploymentInput{
		DeploymentID: uuid.NewString(),
		Title:        "越权查看资料",
		FileName:     "scenario.json",
		Language:     "json",
		Summary:      "用于验证真实 Python 容器生命周期的 IDOR 题",
		Requirement:  "生成一个基础越权题并部署到 Sealos",
		Content:      `{"schemaVersion":"1.0","template":"idor","title":"越权查看资料","background":"普通用户只应查看自己的资料。","task":"找到受保护的另一条资料。","hint":"观察对象编号。","visibleLabel":"我的资料","hiddenLabel":"内部资料"}`,
		Deployment:   &plan,
	})
	if err != nil {
		t.Fatalf("teacher deploy: %v", err)
	}

	runtime := instances.NewService(store.ORM, provider)
	judge := submission.NewService(store.ORM)
	judge.SetInstanceDestroyer(runtime)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	instance, err := runtime.CreatePracticeInstance(ctx, student, deployed.ChallengeID, deployed.RevisionID)
	if err != nil {
		t.Fatalf("student start real instance: %v", err)
	}
	defer func() {
		cleanupCtx, cleanupCancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cleanupCancel()
		_ = runtime.Destroy(cleanupCtx, student, instance.ID)
	}()
	if instance.Status != model.InstanceRunning || instance.EntryURL == "" {
		t.Fatalf("unexpected real instance: %#v", instance)
	}

	response, err := runtime.Proxy(ctx, student, instance.ID, arena.HTTPRequest{Method: "GET", Path: "/profile", RawQuery: "id=1002"})
	if err != nil {
		t.Fatalf("open real instance through Service proxy: %v", err)
	}
	if !regexp.MustCompile(`内部资料`).Match(response.Body) {
		t.Fatalf("real instance returned unexpected page: %s", response.Body)
	}
	flag := regexp.MustCompile(`flag\{[0-9a-f]{32}\}`).FindString(string(response.Body))
	if flag == "" {
		t.Fatalf("student-specific Flag missing from real instance: %s", response.Body)
	}
	result, err := judge.PracticeInstance(ctx, student, instance.ID, flag)
	if err != nil || result.Result != model.SubmissionCorrect || !result.ChallengeSolved {
		t.Fatalf("submit real instance Flag: result=%#v err=%v", result, err)
	}
	closed, err := runtime.Get(ctx, student, instance.ID)
	if err != nil || closed.Status != model.InstanceDestroyed {
		t.Fatalf("real solved instance was not closed: view=%#v err=%v", closed, err)
	}
	t.Logf("teacher publish -> Sealos start -> Service proxy -> Flag submit -> cleanup passed in namespace %s", namespace)
}
