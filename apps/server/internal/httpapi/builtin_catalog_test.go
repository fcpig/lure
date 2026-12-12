package httpapi

import (
	"encoding/json"
	"net/http"
	"regexp"
	"strings"
	"testing"
)

func TestBuiltInCatalogIsReadableAndCannotBeTeacherAuthored(t *testing.T) {
	router := newTestRouter(t)
	teacher := loginAs(t, router, "teacher01", "lure123456")
	student := loginAs(t, router, "student01", "lure123456")

	catalog := requestJSON(t, router, http.MethodGet, "/api/v1/challenges", "", student)
	var payload struct {
		Items []struct {
			ID    string `json:"id"`
			Code  string `json:"code"`
			Title string `json:"title"`
		} `json:"items"`
	}
	if catalog.Code != http.StatusOK || json.Unmarshal(catalog.Body.Bytes(), &payload) != nil || len(payload.Items) != 17 {
		t.Fatalf("catalog response: status=%d body=%s", catalog.Code, catalog.Body.String())
	}
	wantedCodes := map[string]bool{"001": true, "002": true, "005": true, "006": true, "007": true, "008": true, "009": true, "011": true, "012": true, "014": true, "016": true, "017": true, "019": true, "020": true, "022": true, "023": true, "024": true}
	for _, item := range payload.Items {
		if !wantedCodes[item.Code] {
			t.Fatalf("catalog contains unexpected or unpublished challenge: %#v", item)
		}
		delete(wantedCodes, item.Code)
	}
	if len(wantedCodes) != 0 {
		t.Fatalf("catalog is missing published challenges: %#v", wantedCodes)
	}
	if payload.Items[0].ID == "" || payload.Items[0].Title == "" {
		t.Fatalf("catalog item is incomplete: %#v", payload.Items[0])
	}
	detail := requestJSON(t, router, http.MethodGet, "/api/v1/challenges/"+payload.Items[0].ID, "", teacher)
	if detail.Code != http.StatusOK {
		t.Fatalf("teacher cannot read built-in challenge: %d %s", detail.Code, detail.Body.String())
	}
	var challengeDetail struct {
		Revisions []struct {
			ID      string `json:"id"`
			HasFlag bool   `json:"hasFlag"`
		} `json:"revisions"`
	}
	if err := json.Unmarshal(detail.Body.Bytes(), &challengeDetail); err != nil || len(challengeDetail.Revisions) != 1 || !challengeDetail.Revisions[0].HasFlag {
		t.Fatalf("catalog must report one configured final Flag without exposing metadata: err=%v body=%s", err, detail.Body.String())
	}
	created := requestJSON(t, router, http.MethodPost, "/api/v1/challenges", `{"title":"forbidden"}`, teacher)
	if created.Code != http.StatusMethodNotAllowed {
		t.Fatalf("teacher challenge creation status=%d, want 405", created.Code)
	}
}

func TestBuiltInAccountBoundaryRunsFromStartToFlagSubmission(t *testing.T) {
	router := newTestRouter(t)
	student := loginAs(t, router, "student01", "lure123456")
	catalog := requestJSON(t, router, http.MethodGet, "/api/v1/challenges", "", student)
	var list struct {
		Items []struct {
			ID   string `json:"id"`
			Code string `json:"code"`
		} `json:"items"`
	}
	if err := json.Unmarshal(catalog.Body.Bytes(), &list); err != nil {
		t.Fatal(err)
	}
	challengeID := ""
	for _, item := range list.Items {
		if item.Code == "009" {
			challengeID = item.ID
			break
		}
	}
	if challengeID == "" {
		t.Fatal("published 009 challenge was not listed")
	}
	detail := requestJSON(t, router, http.MethodGet, "/api/v1/challenges/"+challengeID, "", student)
	var challenge struct {
		Revisions []struct {
			ID string `json:"id"`
		} `json:"revisions"`
	}
	if detail.Code != http.StatusOK || json.Unmarshal(detail.Body.Bytes(), &challenge) != nil || len(challenge.Revisions) != 1 {
		t.Fatalf("load 009 detail: %d %s", detail.Code, detail.Body.String())
	}
	launch := requestJSON(t, router, http.MethodPost, "/api/v1/arena/instances", `{"challengeId":"`+challengeID+`","revisionId":"`+challenge.Revisions[0].ID+`"}`, student)
	var instance struct {
		ID       string `json:"id"`
		Status   string `json:"status"`
		EntryURL string `json:"entryUrl"`
	}
	if launch.Code != http.StatusCreated || json.Unmarshal(launch.Body.Bytes(), &instance) != nil || instance.ID == "" || instance.Status != "running" {
		t.Fatalf("launch 009: %d %s", launch.Code, launch.Body.String())
	}
	if instance.EntryURL != "/api/v1/arena/instances/"+instance.ID+"/proxy/" {
		t.Fatalf("009 should return its interactive proxy URL, got %q", instance.EntryURL)
	}
	content := requestJSON(t, router, http.MethodGet, "/api/v1/arena/instances/"+instance.ID+"/content", "", student)
	if content.Code != http.StatusOK || !strings.Contains(content.Body.String(), "allow-forms allow-same-origin") {
		t.Fatalf("dynamic sandbox page: %d %s", content.Code, content.Body.String())
	}
	entry := requestJSON(t, router, http.MethodGet, "/api/v1/arena/instances/"+instance.ID+"/proxy/", "", student)
	flagPattern := regexp.MustCompile(`flag\{[0-9a-f]{32}\}`)
	if entry.Code != http.StatusOK || flagPattern.Match(entry.Body.Bytes()) {
		t.Fatalf("009 entry leaked flag: %d %s", entry.Code, entry.Body.String())
	}
	solved := requestJSON(t, router, http.MethodGet, "/api/v1/arena/instances/"+instance.ID+"/proxy/profile?id=1002", "", student)
	flag := flagPattern.FindString(solved.Body.String())
	if solved.Code != http.StatusOK || flag == "" {
		t.Fatalf("009 intended route did not reveal flag: %d %s", solved.Code, solved.Body.String())
	}
	submitted := requestJSON(t, router, http.MethodPost, "/api/v1/submissions", `{"instanceId":"`+instance.ID+`","flag":"`+flag+`"}`, student)
	if submitted.Code != http.StatusCreated || !strings.Contains(submitted.Body.String(), `"result":"correct"`) {
		t.Fatalf("submit 009 flag: %d %s", submitted.Code, submitted.Body.String())
	}
	closed := requestJSON(t, router, http.MethodGet, "/api/v1/arena/instances/"+instance.ID, "", student)
	if closed.Code != http.StatusOK || !strings.Contains(closed.Body.String(), `"status":"deleting"`) {
		t.Fatalf("solved instance cleanup was not queued: %d %s", closed.Code, closed.Body.String())
	}
}
