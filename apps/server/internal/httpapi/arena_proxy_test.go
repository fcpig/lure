package httpapi

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// TestArenaProxyFlowAndSlashRedirect covers the reported "404 page not found"
// on dynamic web challenges: the slash-less proxy entry URL must redirect to
// the canonical trailing-slash form, and the full solve flow (entry page,
// GET hint page, POST solve) must reach the challenge container.
func TestArenaProxyFlowAndSlashRedirect(t *testing.T) {
	router := newTestRouter(t)

	login := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", bytes.NewBufferString(`{"login":"student01","password":"lure123456"}`))
	login.Header.Set("Content-Type", "application/json")
	loginRecorder := httptest.NewRecorder()
	router.ServeHTTP(loginRecorder, login)
	if loginRecorder.Code != http.StatusOK {
		t.Fatalf("login status = %d body = %s", loginRecorder.Code, loginRecorder.Body.String())
	}
	cookie := loginRecorder.Result().Cookies()[0]

	do := func(method, path string, body io.Reader, contentType string) *httptest.ResponseRecorder {
		request := httptest.NewRequest(method, path, body)
		request.Header.Set("Cookie", cookie.Name+"="+cookie.Value)
		if contentType != "" {
			request.Header.Set("Content-Type", contentType)
		}
		recorder := httptest.NewRecorder()
		router.ServeHTTP(recorder, request)
		return recorder
	}

	listRecorder := do(http.MethodGet, "/api/v1/challenges", nil, "")
	if listRecorder.Code != http.StatusOK {
		t.Fatalf("list challenges status = %d body = %s", listRecorder.Code, listRecorder.Body.String())
	}
	var listPayload struct {
		Items []struct {
			ID                string `json:"id"`
			Code              string `json:"code"`
			CurrentRevisionID string `json:"currentRevisionId"`
		} `json:"items"`
	}
	if err := json.Unmarshal(listRecorder.Body.Bytes(), &listPayload); err != nil {
		t.Fatalf("decode challenge list: %v body=%s", err, listRecorder.Body.String())
	}
	var challengeID, revisionID string
	for _, item := range listPayload.Items {
		if item.Code == "011" {
			challengeID, revisionID = item.ID, item.CurrentRevisionID
			break
		}
	}
	if challengeID == "" {
		t.Fatal("challenge 011 not found in catalog")
	}

	body, _ := json.Marshal(map[string]string{"challengeId": challengeID, "revisionId": revisionID})
	createRecorder := do(http.MethodPost, "/api/v1/arena/instances", bytes.NewReader(body), "application/json")
	if createRecorder.Code != http.StatusCreated {
		t.Fatalf("create instance status = %d body = %s", createRecorder.Code, createRecorder.Body.String())
	}
	var instance struct {
		ID       string `json:"id"`
		EntryURL string `json:"entryUrl"`
	}
	if err := json.Unmarshal(createRecorder.Body.Bytes(), &instance); err != nil {
		t.Fatal(err)
	}
	if instance.EntryURL == "" || !strings.HasSuffix(instance.EntryURL, "/proxy/") {
		t.Fatalf("entry url = %q, want basic-web proxy path with trailing slash", instance.EntryURL)
	}

	// A slash-less entry URL (chat clients and manual edits strip it) must
	// redirect instead of falling through to the router's plain 404.
	noSlash := strings.TrimSuffix(instance.EntryURL, "/")
	redirect := do(http.MethodGet, noSlash, nil, "")
	if redirect.Code != http.StatusPermanentRedirect || redirect.Header().Get("Location") != instance.EntryURL {
		t.Errorf("slash-less proxy URL: status=%d location=%q, want 308 redirect to %q",
			redirect.Code, redirect.Header().Get("Location"), instance.EntryURL)
	}

	// Browser form submissions from this page must preserve their same-origin
	// Origin header. `no-referrer` instead makes Fetch send Origin: null, which
	// the origin guard correctly rejects.
	entry := do(http.MethodGet, instance.EntryURL, nil, "")
	if entry.Code != http.StatusOK || !strings.Contains(entry.Body.String(), "审阅接口") {
		t.Errorf("entry page status = %d body prefix = %q", entry.Code, truncateForLog(entry.Body.String()))
	}
	if policy := entry.Header().Get("Referrer-Policy"); policy != "same-origin" {
		t.Errorf("proxy page Referrer-Policy = %q, want same-origin", policy)
	}
	hint := do(http.MethodGet, instance.EntryURL+"review-note", nil, "")
	if hint.Code != http.StatusOK {
		t.Errorf("GET review-note status = %d", hint.Code)
	}
	request := httptest.NewRequest(http.MethodPost, instance.EntryURL+"review-note", strings.NewReader("confirm=yes"))
	request.Host = "arena.example.test"
	request.Header.Set("Cookie", cookie.Name+"="+cookie.Value)
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	request.Header.Set("Origin", "http://arena.example.test")
	request.Header.Set("Sec-Fetch-Site", "same-origin")
	solved := httptest.NewRecorder()
	router.ServeHTTP(solved, request)
	if solved.Code != http.StatusOK || !strings.Contains(solved.Body.String(), "flag{") {
		t.Errorf("POST review-note status = %d body prefix = %q", solved.Code, truncateForLog(solved.Body.String()))
	}
}

func TestArenaProxySupportsNestedChallengePaths(t *testing.T) {
	router := newTestRouter(t)
	student := loginAs(t, router, "student01", "lure123456")

	catalog := requestJSON(t, router, http.MethodGet, "/api/v1/challenges", "", student)
	var list struct {
		Items []struct {
			ID       string `json:"id"`
			Code     string `json:"code"`
			Revision string `json:"currentRevisionId"`
		} `json:"items"`
	}
	if catalog.Code != http.StatusOK || json.Unmarshal(catalog.Body.Bytes(), &list) != nil {
		t.Fatalf("list challenges: %d %s", catalog.Code, catalog.Body.String())
	}

	var challengeID, revisionID string
	for _, item := range list.Items {
		if item.Code == "008" {
			challengeID, revisionID = item.ID, item.Revision
			break
		}
	}
	if challengeID == "" || revisionID == "" {
		t.Fatal("challenge 012 not found in catalog")
	}

	launch := requestJSON(t, router, http.MethodPost, "/api/v1/arena/instances",
		`{"challengeId":"`+challengeID+`","revisionId":"`+revisionID+`"}`, student)
	var instance struct {
		ID string `json:"id"`
	}
	if launch.Code != http.StatusCreated || json.Unmarshal(launch.Body.Bytes(), &instance) != nil || instance.ID == "" {
		t.Fatalf("launch 012: %d %s", launch.Code, launch.Body.String())
	}

	status := requestJSON(t, router, http.MethodGet,
		"/api/v1/arena/instances/"+instance.ID+"/proxy/search?q=%27+OR+1%3D1+--+", "", student)
	if status.Code != http.StatusOK || !strings.Contains(status.Body.String(), "flag{") {
		t.Fatalf("sqlite injection search route: %d %s", status.Code, status.Body.String())
	}
}

func truncateForLog(value string) string {
	if len(value) > 160 {
		return value[:160]
	}
	return value
}
