package arena

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"lure.local/server/internal/challengeruntime"
)

func TestBasicWebRuntimeRevealsOnlyInjectedFlagThroughExercise(t *testing.T) {
	python, err := exec.LookPath("python")
	if err != nil {
		t.Skip("python is not installed")
	}
	for _, scenarioTemplate := range []string{
		challengeruntime.TemplateOverlayBypass,
		challengeruntime.TemplateIDOR,
		challengeruntime.TemplateSQLInjection,
		challengeruntime.TemplateMethodBypass,
		challengeruntime.TemplateWeakPassword,
		challengeruntime.TemplateDebugDisclosure,
		challengeruntime.TemplateBackupDisclosure,
	} {
		t.Run(scenarioTemplate, func(t *testing.T) {
			flag := "flag{runtime_" + scenarioTemplate + "}"
			baseURL, stop := startBasicWebRuntime(t, python, scenarioTemplate, flag)
			defer stop()

			root := getRuntimePage(t, baseURL+"/")
			if strings.Contains(root, flag) {
				t.Fatal("entry page leaked the injected flag")
			}
			if scenarioTemplate == challengeruntime.TemplateMethodBypass {
				if !strings.Contains(root, "请在命令行中自行尝试") {
					t.Fatal("method bypass entry page lost the command-line hint")
				}
				if strings.Contains(root, "改用 POST 验证") || strings.Contains(root, `action="review-note" method="post"`) {
					t.Fatal("method bypass entry page still offers a POST form")
				}
				getReview := getRuntimePage(t, baseURL+"/review-note")
				if !strings.Contains(getReview, "请在命令行中自行尝试") || strings.Contains(getReview, `action="review-note" method="post"`) {
					t.Fatal("GET review response should keep the hint without a POST form")
				}
			}

			var solved string
			switch scenarioTemplate {
			case challengeruntime.TemplateIDOR:
				solved = getRuntimePage(t, baseURL+"/profile?id=1002")
			case challengeruntime.TemplateSQLInjection:
				solved = getRuntimePage(t, baseURL+"/search?q="+url.QueryEscape("' OR 1=1 -- "))
			case challengeruntime.TemplateMethodBypass:
				response, err := http.Post(baseURL+"/review-note", "application/x-www-form-urlencoded", strings.NewReader("confirm=yes"))
				if err != nil {
					t.Fatalf("post method bypass: %v", err)
				}
				defer response.Body.Close()
				body, _ := io.ReadAll(response.Body)
				solved = string(body)
			case challengeruntime.TemplateWeakPassword:
				response, err := http.Post(baseURL+"/login", "application/x-www-form-urlencoded", strings.NewReader("username=admin&password=admin123"))
				if err != nil {
					t.Fatalf("post weak password: %v", err)
				}
				defer response.Body.Close()
				body, _ := io.ReadAll(response.Body)
				solved = string(body)
			case challengeruntime.TemplateDebugDisclosure:
				solved = getRuntimePage(t, baseURL+"/debug/status")
			case challengeruntime.TemplateBackupDisclosure:
				solved = getRuntimePage(t, baseURL+"/download?name=backup.zip")
			case challengeruntime.TemplateOverlayBypass:
				solved = root
				if !strings.Contains(solved, `data-record="internal"`) || !strings.Contains(solved, `data-layer="presentation"`) {
					t.Fatal("overlay exercise did not render the record and presentation layers")
				}
				if strings.Contains(solved, `id="flag-overlay"`) {
					t.Fatal("overlay exercise still exposes the old shortcut selector")
				}
				if !strings.Contains(solved, "MutationObserver") || !strings.Contains(solved, "data-byte") {
					t.Fatal("overlay exercise did not render delayed record fragments")
				}
				if decoded := decodeOverlayRecord(solved); decoded != flag {
					t.Fatalf("overlay fragments decode to %q, want %q", decoded, flag)
				}
				return
			}
			if !strings.Contains(solved, flag) {
				t.Fatalf("intended exercise did not reveal the injected flag: %s", solved)
			}
		})
	}
}

func startBasicWebRuntime(t *testing.T, python, scenarioTemplate, flag string) (string, func()) {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := listener.Addr().(*net.TCPAddr).Port
	_ = listener.Close()

	scenario := challengeruntime.Scenario{
		SchemaVersion: challengeruntime.SchemaVersion,
		Template:      scenarioTemplate, Title: "入门动态题", Background: "这是一个隔离的入门练习环境。",
		Task: "完成页面上的任务并找到完成码。", Hint: "仔细观察请求参数和方法。", VisibleLabel: "公开记录", HiddenLabel: "受保护记录",
	}
	raw, _ := json.Marshal(scenario)
	scenarioPath := filepath.Join(t.TempDir(), "scenario.json")
	if err := os.WriteFile(scenarioPath, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	command := exec.Command(python, "-c", basicWebServerSource)
	command.Env = append(os.Environ(), "LURE_SCENARIO_PATH="+scenarioPath, "LURE_FLAG="+flag, fmt.Sprintf("LURE_PORT=%d", port), "PYTHONDONTWRITEBYTECODE=1")
	if err := command.Start(); err != nil {
		t.Fatalf("start python runtime: %v", err)
	}
	stop := func() {
		if command.Process != nil {
			_ = command.Process.Kill()
		}
		_ = command.Wait()
	}
	baseURL := fmt.Sprintf("http://127.0.0.1:%d", port)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	for {
		request, _ := http.NewRequestWithContext(ctx, http.MethodGet, baseURL+"/", nil)
		response, requestErr := http.DefaultClient.Do(request)
		if requestErr == nil {
			_ = response.Body.Close()
			return baseURL, stop
		}
		if ctx.Err() != nil {
			stop()
			t.Fatalf("python runtime did not become ready: %v", requestErr)
		}
		time.Sleep(25 * time.Millisecond)
	}
}

func decodeOverlayRecord(page string) string {
	fragmentPattern := regexp.MustCompile(`data-slot="(\d+)" data-byte="([0-9a-f]{2})"`)
	matches := fragmentPattern.FindAllStringSubmatch(page, -1)
	if len(matches) == 0 {
		return ""
	}
	key := []byte{0x13, 0x49, 0x97, 0x29, 0xde, 0x07, 0x58}
	decoded := make([]byte, len(matches))
	for _, match := range matches {
		slot, _ := strconv.Atoi(match[1])
		encoded, _ := strconv.ParseUint(match[2], 16, 8)
		if slot < 0 || slot >= len(decoded) {
			return ""
		}
		decoded[slot] = byte(encoded) ^ key[slot%len(key)]
	}
	return string(decoded)
}

func getRuntimePage(t *testing.T, endpoint string) string {
	t.Helper()
	response, err := http.Get(endpoint)
	if err != nil {
		t.Fatalf("get runtime page: %v", err)
	}
	defer response.Body.Close()
	body, err := io.ReadAll(response.Body)
	if err != nil {
		t.Fatal(err)
	}
	return string(body)
}
