package httpapi

import (
	"bytes"
	"context"
	"errors"
	"html"
	"io"
	"log/slog"
	"mime"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"
	"lure.local/server/internal/arena"
	"lure.local/server/internal/auth"
	"lure.local/server/internal/deploymentplan"
	"lure.local/server/internal/instances"
)

type instanceHandler struct{ service *instances.Service }

func (handler instanceHandler) summary(writer http.ResponseWriter, request *http.Request) {
	actor, _ := auth.UserFromContext(request.Context())
	summary, err := handler.service.TeacherRuntimeSummary(request.Context(), actor)
	if err != nil {
		writeInstanceError(writer, request, err)
		return
	}
	writeJSON(writer, http.StatusOK, summary)
}

func (handler instanceHandler) running(writer http.ResponseWriter, request *http.Request) {
	actor, _ := auth.UserFromContext(request.Context())
	items, err := handler.service.TeacherRunningInstances(request.Context(), actor)
	if err != nil {
		writeInstanceError(writer, request, err)
		return
	}
	writeJSON(writer, http.StatusOK, map[string]any{"items": items})
}

func (handler instanceHandler) create(writer http.ResponseWriter, request *http.Request) {
	var input struct {
		TrainingChallengeID string `json:"trainingChallengeId"`
		ChallengeID         string `json:"challengeId"`
		RevisionID          string `json:"revisionId"`
	}
	if !decodeJSONLimit(writer, request, &input, 32<<10) {
		return
	}
	actor, _ := auth.UserFromContext(request.Context())
	var view instances.View
	var err error
	switch {
	case input.TrainingChallengeID != "" && input.ChallengeID == "" && input.RevisionID == "":
		view, err = handler.service.Create(request.Context(), actor, input.TrainingChallengeID)
	case input.TrainingChallengeID == "" && input.ChallengeID != "" && input.RevisionID != "":
		view, err = handler.service.CreatePracticeInstance(request.Context(), actor, input.ChallengeID, input.RevisionID)
	default:
		err = instances.ErrConflict
	}
	if err != nil {
		writeInstanceError(writer, request, err)
		return
	}
	writeJSON(writer, http.StatusCreated, view)
}

func (handler instanceHandler) createTest(writer http.ResponseWriter, request *http.Request) {
	var input struct {
		ChallengeID string `json:"challengeId"`
		RevisionID  string `json:"revisionId"`
	}
	if !decodeJSONLimit(writer, request, &input, 32<<10) {
		return
	}
	actor, _ := auth.UserFromContext(request.Context())
	view, err := handler.service.CreateTestInstance(request.Context(), actor, input.ChallengeID, input.RevisionID)
	if err != nil {
		writeInstanceError(writer, request, err)
		return
	}
	writeJSON(writer, http.StatusCreated, view)
}

func (handler instanceHandler) get(writer http.ResponseWriter, request *http.Request) {
	actor, _ := auth.UserFromContext(request.Context())
	view, err := handler.service.Get(request.Context(), actor, chi.URLParam(request, "instanceId"))
	if err != nil {
		writeInstanceError(writer, request, err)
		return
	}
	writeJSON(writer, http.StatusOK, view)
}

func (handler instanceHandler) staticAttachment(writer http.ResponseWriter, request *http.Request) {
	actor, _ := auth.UserFromContext(request.Context())
	download, err := handler.service.OpenStaticAttachment(request.Context(), actor, chi.URLParam(request, "revisionId"), request.URL.Query().Get("trainingChallengeId"))
	if err != nil {
		writeAttachmentDownloadError(writer, request, err)
		return
	}
	defer download.Body.Close()
	writer.Header().Set("Content-Type", download.ContentType)
	writer.Header().Set("Content-Length", strconv.FormatInt(download.Size, 10))
	writer.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": download.FileName}))
	writer.Header().Set("Cache-Control", "no-store")
	writer.Header().Set("X-Content-Type-Options", "nosniff")
	writer.WriteHeader(http.StatusOK)
	if request.Method != http.MethodHead {
		_, _ = io.Copy(writer, io.LimitReader(download.Body, 20<<20))
	}
}

func (handler instanceHandler) content(writer http.ResponseWriter, request *http.Request) {
	actor, _ := auth.UserFromContext(request.Context())
	instanceID := chi.URLParam(request, "instanceId")
	runtimeTemplate, err := handler.service.RuntimeTemplate(request.Context(), actor, instanceID)
	if err != nil {
		writeInstanceError(writer, request, err)
		return
	}
	if runtimeTemplate == deploymentplan.RuntimeBasicWeb || runtimeTemplate == deploymentplan.RuntimeFileDownload || runtimeTemplate == deploymentplan.RuntimeCustomImage {
		proxyURL := "/api/v1/arena/instances/" + instanceID + "/proxy/"
		sandbox := "allow-forms allow-same-origin"
		if runtimeTemplate == deploymentplan.RuntimeCustomImage {
			// Custom applications may need client-side JavaScript, but keeping
			// an opaque sandbox origin prevents them from reading Lure cookies.
			sandbox = "allow-forms allow-scripts"
		}
		page := "<!doctype html><html lang=\"zh-CN\"><head><meta charset=\"utf-8\"><meta name=\"viewport\" content=\"width=device-width,initial-scale=1\"><title>Lure 题目环境</title><style>html,body,iframe{width:100%;height:100%;margin:0;border:0;display:block;background:#fff}</style><script defer src=\"/api/v1/arena/instances/" + url.PathEscape(instanceID) + "/runtime-close.js\"></script></head><body><iframe title=\"题目环境\" sandbox=\"" + sandbox + "\" src=\"" + html.EscapeString(proxyURL) + "\"></iframe></body></html>"
		setArenaDocumentHeaders(writer, "text/html; charset=utf-8", "default-src 'none'; frame-src 'self'; script-src 'self'; style-src 'unsafe-inline'; base-uri 'none'")
		writer.WriteHeader(http.StatusOK)
		_, _ = writer.Write([]byte(page))
		return
	}
	content, err := handler.service.Content(request.Context(), actor, instanceID)
	if err != nil {
		writeInstanceError(writer, request, err)
		return
	}
	// The generated page may contain JavaScript. Keep it in a sandboxed opaque
	// origin so it cannot read Lure cookies or call authenticated platform APIs.
	page := "<!doctype html><html lang=\"zh-CN\"><head><meta charset=\"utf-8\"><meta name=\"viewport\" content=\"width=device-width,initial-scale=1\"><title>Lure 题目环境</title><style>html,body,iframe{width:100%;height:100%;margin:0;border:0;display:block;background:#fff}</style><script defer src=\"/api/v1/arena/instances/" + url.PathEscape(instanceID) + "/runtime-close.js\"></script></head><body><iframe title=\"题目环境\" sandbox=\"allow-forms allow-scripts\" srcdoc=\"" + html.EscapeString(string(content)) + "\"></iframe></body></html>"
	setArenaDocumentHeaders(writer, "text/html; charset=utf-8", "default-src 'none'; frame-src 'self' data: blob:; script-src 'self' 'unsafe-inline'; style-src 'unsafe-inline'; img-src data: blob:; font-src data:")
	writer.WriteHeader(http.StatusOK)
	_, _ = writer.Write([]byte(page))
}

// runtimeCloseScript is loaded by the student-facing runtime tab. It avoids
// relying on the challenge application's HTML/JS and works for both the
// proxied dynamic page and the sandbox wrapper used by static runtimes.
func (handler instanceHandler) runtimeCloseScript(writer http.ResponseWriter, request *http.Request) {
	actor, _ := auth.UserFromContext(request.Context())
	instanceID := chi.URLParam(request, "instanceId")
	if _, err := handler.service.Get(request.Context(), actor, instanceID); err != nil {
		writeInstanceError(writer, request, err)
		return
	}
	writer.Header().Set("Content-Type", "application/javascript; charset=utf-8")
	writer.Header().Set("Cache-Control", "no-store")
	writer.Header().Set("X-Content-Type-Options", "nosniff")
	writer.WriteHeader(http.StatusOK)
	script := "(() => { let released = false; const release = () => { if (released) return; released = true; const url = '/api/v1/arena/instances/" + url.PathEscape(instanceID) + "/release'; try { if (navigator.sendBeacon && navigator.sendBeacon(url)) return; } catch (_) {} void fetch(url, { method: 'POST', credentials: 'include', keepalive: true, headers: { accept: 'application/json' } }).catch(() => {}); }; addEventListener('pagehide', (event) => { if (!event.persisted) release(); }, { once: true }); })();"
	_, _ = writer.Write([]byte(script))
}

// proxyRedirect sends slash-less proxy entry URLs to the canonical trailing
// slash form. The relative links and form actions inside challenge pages only
// resolve correctly against the trailing-slash base path.
func (handler instanceHandler) proxyRedirect(writer http.ResponseWriter, request *http.Request) {
	instanceID := chi.URLParam(request, "instanceId")
	target := "/api/v1/arena/instances/" + url.PathEscape(instanceID) + "/proxy/"
	http.Redirect(writer, request, target, http.StatusPermanentRedirect)
}

func (handler instanceHandler) proxy(writer http.ResponseWriter, request *http.Request) {
	actor, _ := auth.UserFromContext(request.Context())
	allowedMethods, err := handler.service.AllowedProxyMethods(request.Context(), actor, chi.URLParam(request, "instanceId"))
	if err != nil {
		writeInstanceError(writer, request, err)
		return
	}
	if !proxyMethodAllowed(allowedMethods, request.Method) {
		writer.Header().Set("Allow", strings.Join(allowedMethods, ", "))
		writeError(writer, request, http.StatusMethodNotAllowed, "method_not_allowed", "该题目未声明此请求方法")
		return
	}
	contentType := strings.TrimSpace(request.Header.Get("Content-Type"))
	if requestHasBodyMethod(request.Method) && contentType != "" && !allowedChallengeContentType(contentType) {
		writeError(writer, request, http.StatusUnsupportedMediaType, "unsupported_media_type", "题目请求格式不受支持")
		return
	}
	request.Body = http.MaxBytesReader(writer, request.Body, 64<<10)
	proxyPath := "/" + strings.TrimPrefix(chi.URLParam(request, "*"), "/")
	if proxyPath == "/download" {
		if request.Method != http.MethodGet && request.Method != http.MethodHead {
			writeError(writer, request, http.StatusMethodNotAllowed, "method_not_allowed", "附件只支持下载")
			return
		}
		download, err := handler.service.OpenAttachment(request.Context(), actor, chi.URLParam(request, "instanceId"))
		if err != nil {
			writeAttachmentDownloadError(writer, request, err)
			return
		}
		defer download.Body.Close()
		writer.Header().Set("Content-Type", download.ContentType)
		writer.Header().Set("Content-Length", strconv.FormatInt(download.Size, 10))
		writer.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": download.FileName}))
		writer.Header().Set("Cache-Control", "no-store")
		writer.Header().Set("X-Content-Type-Options", "nosniff")
		writer.WriteHeader(http.StatusOK)
		if request.Method != http.MethodHead {
			_, _ = io.Copy(writer, io.LimitReader(download.Body, 20<<20))
		}
		return
	}
	response, err := handler.service.Proxy(request.Context(), actor, chi.URLParam(request, "instanceId"), arena.HTTPRequest{
		Method: request.Method, Path: proxyPath, RawQuery: request.URL.RawQuery,
		ContentType: contentType, Body: request.Body,
	})
	if err != nil {
		writeInstanceError(writer, request, err)
		return
	}
	responseType := strings.TrimSpace(response.ContentType)
	if responseType == "" {
		responseType = "text/html; charset=utf-8"
	}
	responseBody := response.Body
	if request.Method != http.MethodHead && response.StatusCode >= http.StatusOK && response.StatusCode < http.StatusMultipleChoices && strings.HasPrefix(strings.ToLower(responseType), "text/html") {
		responseBody = injectRuntimeCloseScript(responseBody, chi.URLParam(request, "instanceId"))
	}
	setArenaDocumentHeaders(writer, responseType, "default-src 'none'; script-src 'self'; style-src 'unsafe-inline'; img-src data:; form-action 'self'; base-uri 'none'; frame-ancestors 'self'")
	writer.WriteHeader(response.StatusCode)
	if request.Method != http.MethodHead {
		_, _ = writer.Write(responseBody)
	}
}

func proxyMethodAllowed(allowed []string, method string) bool {
	for _, value := range allowed {
		if method == value {
			return true
		}
	}
	return false
}

func requestHasBodyMethod(method string) bool {
	return method == http.MethodPost || method == http.MethodPut || method == http.MethodPatch || method == http.MethodDelete
}

func injectRuntimeCloseScript(body []byte, instanceID string) []byte {
	tag := []byte("<script defer src=\"/api/v1/arena/instances/" + url.PathEscape(instanceID) + "/runtime-close.js\"></script>")
	lowerBody := bytes.ToLower(body)
	if index := bytes.Index(lowerBody, []byte("</head>")); index >= 0 {
		result := make([]byte, 0, len(body)+len(tag))
		result = append(result, body[:index]...)
		result = append(result, tag...)
		result = append(result, body[index:]...)
		return result
	}
	return append(append(body[:0:0], body...), tag...)
}

func writeAttachmentDownloadError(writer http.ResponseWriter, request *http.Request, err error) {
	switch {
	case errors.Is(err, instances.ErrAttachmentDownloadLimit):
		writeError(writer, request, http.StatusTooManyRequests, "attachment_download_limit", "附件下载次数已达上限")
	case errors.Is(err, instances.ErrAttachmentDownloadWait):
		writeError(writer, request, http.StatusTooManyRequests, "attachment_download_wait", "两次附件下载至少间隔 10 秒，请稍后再试")
	case errors.Is(err, instances.ErrAttachmentUnavailable):
		slog.Warn("challenge attachment unavailable",
			"requestId", middleware.GetReqID(request.Context()),
			"instanceId", chi.URLParam(request, "instanceId"),
			"error", err)
		writeError(writer, request, http.StatusServiceUnavailable, "attachment_unavailable", "题目附件暂时不可用，请联系教师")
	default:
		writeInstanceError(writer, request, err)
	}
}

func allowedChallengeContentType(value string) bool {
	value = strings.ToLower(value)
	return strings.HasPrefix(value, "application/x-www-form-urlencoded") || strings.HasPrefix(value, "application/json") || strings.HasPrefix(value, "application/merge-patch+json") || strings.HasPrefix(value, "text/plain")
}

func (handler instanceHandler) destroy(writer http.ResponseWriter, request *http.Request) {
	actor, _ := auth.UserFromContext(request.Context())
	if err := handler.service.Destroy(request.Context(), actor, chi.URLParam(request, "instanceId")); err != nil {
		if errors.Is(err, instances.ErrProvider) {
			writeError(writer, request, http.StatusBadGateway, instances.FailureCleanupProvider, "题目环境清理失败，系统会继续重试")
			return
		}
		writeInstanceError(writer, request, err)
		return
	}
	writer.WriteHeader(http.StatusNoContent)
}

func (handler instanceHandler) release(writer http.ResponseWriter, request *http.Request) {
	actor, _ := auth.UserFromContext(request.Context())
	// A lifecycle beacon is expected to outlive the browser request. The
	// service detaches provider cleanup, while the reconciler retries it.
	if err := handler.service.Destroy(context.WithoutCancel(request.Context()), actor, chi.URLParam(request, "instanceId")); err != nil {
		if errors.Is(err, instances.ErrProvider) {
			writer.WriteHeader(http.StatusNoContent)
			return
		}
		writeInstanceError(writer, request, err)
		return
	}
	writer.WriteHeader(http.StatusNoContent)
}

func writeInstanceError(writer http.ResponseWriter, request *http.Request, err error) {
	switch {
	case errors.Is(err, instances.ErrForbidden):
		writeError(writer, request, http.StatusForbidden, "forbidden", "没有权限操作该题目环境")
	case errors.Is(err, instances.ErrNotFound):
		writeError(writer, request, http.StatusNotFound, "not_found", "题目环境或训练题不存在")
	case errors.Is(err, instances.ErrConflict):
		writeError(writer, request, http.StatusConflict, "instance_conflict", "题目当前不可启动，或已有环境正在运行")
	case errors.Is(err, instances.ErrCapacity):
		writeError(writer, request, http.StatusTooManyRequests, "instance_capacity_reached", "题目环境已达到安全数量上限，请稍后再试")
	case errors.Is(err, instances.ErrMethodNotAllowed):
		writeError(writer, request, http.StatusMethodNotAllowed, "method_not_allowed", "该题目未声明此请求方法")
	case errors.Is(err, instances.ErrDailyStartLimit):
		writeError(writer, request, http.StatusTooManyRequests, "daily_arena_start_limit", "今天已启动 20 个题目环境，先休息一下，明天再继续吧")
	case errors.Is(err, instances.ErrProvider):
		writeError(writer, request, http.StatusBadGateway, instances.FailureStartProvider, "Sealos 题目环境操作失败，请稍后重试")
	default:
		writeInternalError(writer, request)
	}
}
