package httpapi

import (
	"errors"
	"net/http"

	"github.com/go-chi/chi/v5"
	"lure.local/server/internal/auth"
	"lure.local/server/internal/notification"
)

type notificationHandler struct{ service *notification.Service }

func (handler notificationHandler) list(writer http.ResponseWriter, request *http.Request) {
	actor, _ := auth.UserFromContext(request.Context())
	result, err := handler.service.List(request.Context(), actor)
	if err != nil {
		writeNotificationError(writer, request, err)
		return
	}
	writeJSON(writer, http.StatusOK, result)
}

func (handler notificationHandler) send(writer http.ResponseWriter, request *http.Request) {
	var input notification.SendInput
	if !decodeJSON(writer, request, &input) {
		return
	}
	actor, _ := auth.UserFromContext(request.Context())
	view, err := handler.service.Send(request.Context(), actor, input)
	if err != nil {
		writeNotificationError(writer, request, err)
		return
	}
	writeJSON(writer, http.StatusCreated, view)
}

func (handler notificationHandler) markRead(writer http.ResponseWriter, request *http.Request) {
	actor, _ := auth.UserFromContext(request.Context())
	if err := handler.service.MarkRead(request.Context(), actor, chi.URLParam(request, "notificationId")); err != nil {
		writeNotificationError(writer, request, err)
		return
	}
	writer.WriteHeader(http.StatusNoContent)
}

func (handler notificationHandler) delete(writer http.ResponseWriter, request *http.Request) {
	actor, _ := auth.UserFromContext(request.Context())
	if err := handler.service.Delete(request.Context(), actor, chi.URLParam(request, "notificationId")); err != nil {
		writeNotificationError(writer, request, err)
		return
	}
	writer.WriteHeader(http.StatusNoContent)
}

func writeNotificationError(writer http.ResponseWriter, request *http.Request, err error) {
	switch {
	case errors.Is(err, notification.ErrInvalidInput):
		writeError(writer, request, http.StatusBadRequest, "invalid_request", "通知正文不能为空且不能超过 1000 字")
	case errors.Is(err, notification.ErrForbidden):
		writeError(writer, request, http.StatusForbidden, "forbidden", "无权操作该通知或接收对象")
	case errors.Is(err, notification.ErrNotFound):
		writeError(writer, request, http.StatusNotFound, "not_found", "通知或接收对象不存在")
	case errors.Is(err, notification.ErrNoRecipients):
		writeError(writer, request, http.StatusConflict, "no_recipients", "所选范围暂时没有可接收通知的学生")
	case errors.Is(err, notification.ErrArchived):
		writeError(writer, request, http.StatusConflict, "class_archived", "归档班级不能发送新通知")
	default:
		writeInternalError(writer, request)
	}
}
