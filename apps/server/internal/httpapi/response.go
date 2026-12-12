package httpapi

import (
	"encoding/json"
	"io"
	"net/http"

	"github.com/go-chi/chi/v5/middleware"
)

func decodeJSON(writer http.ResponseWriter, request *http.Request, target any) bool {
	return decodeJSONLimit(writer, request, target, 64<<10)
}

// decodeJSONLimit is decodeJSON with a larger body budget for endpoints that
// accept inline base64 payloads such as chat image attachments.
func decodeJSONLimit(writer http.ResponseWriter, request *http.Request, target any, maxBytes int64) bool {
	request.Body = http.MaxBytesReader(writer, request.Body, maxBytes)
	decoder := json.NewDecoder(request.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil || decoder.Decode(&struct{}{}) != io.EOF {
		writeError(writer, request, http.StatusBadRequest, "invalid_request", "请求格式不正确或体积超限")
		return false
	}
	return true
}

func writeInternalError(writer http.ResponseWriter, request *http.Request) {
	writeError(writer, request, http.StatusInternalServerError, "internal_error", "服务暂时不可用")
}

type ErrorResponse struct {
	Code      string `json:"code"`
	Message   string `json:"message"`
	RequestID string `json:"requestId,omitempty"`
}

func writeJSON(writer http.ResponseWriter, status int, value any) {
	writer.Header().Set("Content-Type", "application/json; charset=utf-8")
	writer.WriteHeader(status)
	_ = json.NewEncoder(writer).Encode(value)
}

func writeError(writer http.ResponseWriter, request *http.Request, status int, code, message string) {
	writeJSON(writer, status, ErrorResponse{
		Code:      code,
		Message:   message,
		RequestID: middleware.GetReqID(request.Context()),
	})
}
