package httpapi

import (
	"encoding/json"
	"net/http"
	"testing"
)

func TestTeacherCanSendNotificationsToClassAndAllStudents(t *testing.T) {
	router := newTestRouter(t)
	teacherCookie := loginAs(t, router, "teacher01", "lure123456")

	classesResponse := requestJSON(t, router, http.MethodGet, "/api/v1/classes", "", teacherCookie)
	if classesResponse.Code != http.StatusOK {
		t.Fatalf("list classes status = %d, body = %s", classesResponse.Code, classesResponse.Body.String())
	}
	var classes struct {
		Items []struct {
			ID   string `json:"id"`
			Name string `json:"name"`
		} `json:"items"`
	}
	if err := json.Unmarshal(classesResponse.Body.Bytes(), &classes); err != nil || len(classes.Items) == 0 {
		t.Fatalf("decode classes: %v, body = %s", err, classesResponse.Body.String())
	}

	// Teacher class listing is newest-first; locate the deterministic class that
	// actually contains student01 instead of relying on slice order.
	classID := ""
	for _, class := range classes.Items {
		membersResponse := requestJSON(t, router, http.MethodGet, "/api/v1/classes/"+class.ID+"/members", "", teacherCookie)
		var members struct {
			Items []struct {
				Username string `json:"username"`
			} `json:"items"`
		}
		if membersResponse.Code != http.StatusOK || json.Unmarshal(membersResponse.Body.Bytes(), &members) != nil {
			continue
		}
		for _, member := range members.Items {
			if member.Username == "student01" {
				classID = class.ID
				break
			}
		}
		if classID != "" {
			break
		}
	}
	if classID == "" {
		t.Fatal("could not find a teacher-owned class containing student01")
	}

	classNotice := requestJSON(t, router, http.MethodPost, "/api/v1/notifications", `{"title":"课堂提醒","content":"请按时完成本周练习。","targetType":"class","targetId":"`+classID+`"}`, teacherCookie)
	if classNotice.Code != http.StatusCreated {
		t.Fatalf("send class notification status = %d, body = %s", classNotice.Code, classNotice.Body.String())
	}

	allNotice := requestJSON(t, router, http.MethodPost, "/api/v1/notifications", `{"content":"平台将在今晚维护。","targetType":"all"}`, teacherCookie)
	if allNotice.Code != http.StatusCreated {
		t.Fatalf("send all notification status = %d, body = %s", allNotice.Code, allNotice.Body.String())
	}

	studentCookie := loginAs(t, router, "student01", "lure123456")
	received := requestJSON(t, router, http.MethodGet, "/api/v1/notifications", "", studentCookie)
	if received.Code != http.StatusOK {
		t.Fatalf("list student notifications status = %d, body = %s", received.Code, received.Body.String())
	}
	var list struct {
		Items []struct {
			ID     string  `json:"id"`
			Title  string  `json:"title"`
			ReadAt *string `json:"readAt"`
		} `json:"items"`
	}
	if err := json.Unmarshal(received.Body.Bytes(), &list); err != nil {
		t.Fatalf("decode student notifications: %v", err)
	}
	if len(list.Items) != 2 {
		t.Fatalf("student notifications = %d, want 2", len(list.Items))
	}
	for _, item := range list.Items {
		if item.ReadAt != nil {
			t.Fatalf("new notification %q is already read", item.Title)
		}
	}
	if response := requestJSON(t, router, http.MethodPatch, "/api/v1/notifications/"+list.Items[0].ID+"/read", "", studentCookie); response.Code != http.StatusNoContent {
		t.Fatalf("mark notification read status = %d, body = %s", response.Code, response.Body.String())
	}
}

func TestTeacherCannotSendNotificationToAnotherTeachersClass(t *testing.T) {
	router := newTestRouter(t)
	ownerCookie := loginAs(t, router, "teacher01", "lure123456")
	classesResponse := requestJSON(t, router, http.MethodGet, "/api/v1/classes", "", ownerCookie)
	var classes struct {
		Items []struct {
			ID string `json:"id"`
		} `json:"items"`
	}
	if err := json.Unmarshal(classesResponse.Body.Bytes(), &classes); err != nil || len(classes.Items) == 0 {
		t.Fatalf("decode owner classes: %v", err)
	}

	otherTeacherCookie := loginAs(t, router, "teacher02", "lure123456")
	response := requestJSON(t, router, http.MethodPost, "/api/v1/notifications", `{"content":"不应发送。","targetType":"class","targetId":"`+classes.Items[0].ID+`"}`, otherTeacherCookie)
	if response.Code != http.StatusForbidden {
		t.Fatalf("cross-owner notification status = %d, body = %s", response.Code, response.Body.String())
	}
}
