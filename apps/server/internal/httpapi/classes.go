package httpapi

import (
	"errors"
	"net/http"

	"github.com/go-chi/chi/v5"
	"lure.local/server/internal/auth"
	"lure.local/server/internal/classroom"
)

type classHandler struct{ service *classroom.Service }

type classRequest struct {
	Name        string   `json:"name"`
	Description string   `json:"description"`
	Archived    *bool    `json:"archived,omitempty"`
	StudentIDs  []string `json:"studentIds,omitempty"`
}

type addMemberRequest struct {
	Login string `json:"login"`
}

func (handler classHandler) students(writer http.ResponseWriter, request *http.Request) {
	actor, _ := auth.UserFromContext(request.Context())
	items, err := handler.service.Students(request.Context(), actor)
	if err != nil {
		writeClassError(writer, request, err)
		return
	}
	writeJSON(writer, http.StatusOK, map[string]any{"items": items})
}

func (handler classHandler) list(writer http.ResponseWriter, request *http.Request) {
	actor, _ := auth.UserFromContext(request.Context())
	items, err := handler.service.List(request.Context(), actor)
	if err != nil {
		writeClassError(writer, request, err)
		return
	}
	writeJSON(writer, http.StatusOK, map[string]any{"items": items})
}

func (handler classHandler) create(writer http.ResponseWriter, request *http.Request) {
	var input classRequest
	if !decodeJSON(writer, request, &input) {
		return
	}
	actor, _ := auth.UserFromContext(request.Context())
	class, err := handler.service.CreateWithStudents(request.Context(), actor, input.Name, input.Description, input.StudentIDs)
	if err != nil {
		writeClassError(writer, request, err)
		return
	}
	writeJSON(writer, http.StatusCreated, class)
}

func (handler classHandler) update(writer http.ResponseWriter, request *http.Request) {
	var input classRequest
	if !decodeJSON(writer, request, &input) {
		return
	}
	actor, _ := auth.UserFromContext(request.Context())
	err := handler.service.Update(request.Context(), actor, chi.URLParam(request, "classId"), input.Name, input.Description, input.Archived)
	if err != nil {
		writeClassError(writer, request, err)
		return
	}
	writer.WriteHeader(http.StatusNoContent)
}

func (handler classHandler) members(writer http.ResponseWriter, request *http.Request) {
	actor, _ := auth.UserFromContext(request.Context())
	items, err := handler.service.Members(request.Context(), actor, chi.URLParam(request, "classId"))
	if err != nil {
		writeClassError(writer, request, err)
		return
	}
	writeJSON(writer, http.StatusOK, map[string]any{"items": items})
}

func (handler classHandler) addMember(writer http.ResponseWriter, request *http.Request) {
	var input addMemberRequest
	if !decodeJSON(writer, request, &input) {
		return
	}
	actor, _ := auth.UserFromContext(request.Context())
	err := handler.service.AddExisting(request.Context(), actor, chi.URLParam(request, "classId"), input.Login)
	if err != nil {
		writeClassError(writer, request, err)
		return
	}
	writer.WriteHeader(http.StatusNoContent)
}

func (handler classHandler) removeMember(writer http.ResponseWriter, request *http.Request) {
	actor, _ := auth.UserFromContext(request.Context())
	err := handler.service.RemoveMember(request.Context(), actor, chi.URLParam(request, "classId"), chi.URLParam(request, "userId"))
	if err != nil {
		writeClassError(writer, request, err)
		return
	}
	writer.WriteHeader(http.StatusNoContent)
}

func (handler classHandler) smartAnalytics(writer http.ResponseWriter, request *http.Request) {
	actor, _ := auth.UserFromContext(request.Context())
	view, err := handler.service.SmartAnalytics(request.Context(), actor, chi.URLParam(request, "classId"))
	if err != nil {
		writeClassError(writer, request, err)
		return
	}
	writeJSON(writer, http.StatusOK, view)
}

func writeClassError(writer http.ResponseWriter, request *http.Request, err error) {
	switch {
	case errors.Is(err, classroom.ErrInvalidInput):
		writeError(writer, request, http.StatusBadRequest, "invalid_request", "班级或成员信息不符合要求")
	case errors.Is(err, classroom.ErrForbidden):
		writeError(writer, request, http.StatusForbidden, "forbidden", "无权管理该班级")
	case errors.Is(err, classroom.ErrNotFound):
		writeError(writer, request, http.StatusNotFound, "not_found", "班级或用户不存在")
	case errors.Is(err, classroom.ErrConflict):
		writeError(writer, request, http.StatusConflict, "conflict", "学生已在其他班级，或成员关系已存在")
	case errors.Is(err, classroom.ErrArchived):
		writeError(writer, request, http.StatusConflict, "class_archived", "班级已归档，仅可查看历史记录")
	default:
		writeInternalError(writer, request)
	}
}
