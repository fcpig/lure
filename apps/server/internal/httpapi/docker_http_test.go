package httpapi

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"lure.local/server/internal/challenge"
)

func TestDockerChallengeHTTPFlowFromDraftToCatalog(t *testing.T) {
	router := newTestRouter(t)
	teacherCookie := loginAs(t, router, "teacher01", "lure123456")
	image := "registry.example.com/team/web:2026-09@sha256:0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	input := map[string]any{"title": "订单越权", "description": "访问另一条订单并提交 Flag。", "category": "web", "difficulty": "easy", "image": image, "port": 8080, "teachingGuide": dockerTeachingGuidePayload()}
	body, err := json.Marshal(input)
	if err != nil {
		t.Fatal(err)
	}
	createdResponse := requestJSON(t, router, http.MethodPost, "/api/v1/challenges/docker", string(body), teacherCookie)
	if createdResponse.Code != http.StatusCreated {
		t.Fatalf("create status = %d, body = %s", createdResponse.Code, createdResponse.Body.String())
	}
	var created challenge.DockerChallengeView
	if err := json.Unmarshal(createdResponse.Body.Bytes(), &created); err != nil {
		t.Fatal(err)
	}
	if created.Published || created.Status != "draft" {
		t.Fatalf("unexpected draft response: %#v", created)
	}
	if len(created.TeachingGuide.Steps) != 2 {
		t.Fatalf("teaching guide missing from response: %#v", created.TeachingGuide)
	}
	input["title"] = "订单越权（修订）"
	body, err = json.Marshal(input)
	if err != nil {
		t.Fatal(err)
	}
	updatedResponse := requestJSON(t, router, http.MethodPatch, "/api/v1/challenges/docker/"+created.ID, string(body), teacherCookie)
	if updatedResponse.Code != http.StatusOK || !strings.Contains(updatedResponse.Body.String(), "订单越权（修订）") {
		t.Fatalf("update draft status=%d body=%s", updatedResponse.Code, updatedResponse.Body.String())
	}
	testResponse := requestJSON(t, router, http.MethodPost, "/api/v1/arena/test-instances", fmt.Sprintf(`{"challengeId":%q,"revisionId":%q}`, created.ID, created.RevisionID), teacherCookie)
	if testResponse.Code != http.StatusCreated {
		t.Fatalf("test status = %d, body = %s", testResponse.Code, testResponse.Body.String())
	}
	var testInstance struct {
		ID       string `json:"id"`
		EntryURL string `json:"entryUrl"`
	}
	if err := json.Unmarshal(testResponse.Body.Bytes(), &testInstance); err != nil {
		t.Fatal(err)
	}
	if testInstance.ID == "" || testInstance.EntryURL == "" {
		t.Fatalf("test instance missing lifecycle fields: %#v", testInstance)
	}
	contentResponse := requestJSON(t, router, http.MethodGet, "/api/v1/arena/instances/"+testInstance.ID+"/content", "", teacherCookie)
	if contentResponse.Code != http.StatusOK || !strings.Contains(contentResponse.Body.String(), "/proxy/") || !strings.Contains(contentResponse.Body.String(), "runtime-close.js") {
		t.Fatalf("custom image wrapper missing proxy or close hook: status=%d body=%s", contentResponse.Code, contentResponse.Body.String())
	}
	stopResponse := requestJSON(t, router, http.MethodDelete, "/api/v1/arena/instances/"+testInstance.ID, "", teacherCookie)
	if stopResponse.Code != http.StatusNoContent {
		t.Fatalf("stop status = %d, body = %s", stopResponse.Code, stopResponse.Body.String())
	}
	publishResponse := requestJSON(t, router, http.MethodPost, "/api/v1/challenges/docker/"+created.ID+"/publish", "", teacherCookie)
	if publishResponse.Code != http.StatusOK {
		t.Fatalf("publish status = %d, body = %s", publishResponse.Code, publishResponse.Body.String())
	}
	studentCookie := loginAs(t, router, "student01", "lure123456")
	studentCatalog := requestJSON(t, router, http.MethodGet, "/api/v1/challenges", "", studentCookie)
	if studentCatalog.Code != http.StatusOK || !containsJSONID(studentCatalog.Body.Bytes(), created.ID) {
		t.Fatalf("published image challenge missing from student catalog: status=%d body=%s", studentCatalog.Code, studentCatalog.Body.String())
	}
}

func dockerTeachingGuidePayload() map[string]any {
	return map[string]any{
		"principles": "验证对象归属校验是否由服务端正确执行。", "learningObjectives": "建立正常访问基线并比较授权结果。",
		"environment": "仅在题目提供的隔离服务和账号范围内完成验证。", "keyObservations": "比较对象标识变化前后的状态码和响应内容。",
		"steps":          []map[string]string{{"action": "先记录当前账号访问自身对象时的正常响应。", "evidence": "能说明正常状态码和关键页面字段。"}, {"action": "仅改变对象标识并比较授权结果。", "evidence": "能确认响应是否出现可解释的授权差异。"}},
		"commonPitfalls": "不要扫描题目范围外地址，也不要把普通提示当作完成信息。", "hintStrategy": "先询问学生观察到的现象，再提示一个最小比较动作。",
	}
}

func containsJSONID(payload []byte, id string) bool {
	var body struct {
		Items []struct {
			ID string `json:"id"`
		} `json:"items"`
	}
	if json.Unmarshal(payload, &body) != nil {
		return false
	}
	for _, item := range body.Items {
		if item.ID == id {
			return true
		}
	}
	return false
}
