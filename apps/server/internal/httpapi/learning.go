package httpapi

import (
	"errors"
	"net/http"

	"github.com/go-chi/chi/v5"
	"lure.local/server/internal/auth"
	"lure.local/server/internal/learning"
)

type learningHandler struct {
	service     *learning.Service
	wakeProfile func()
}

func (handler learningHandler) overview(writer http.ResponseWriter, request *http.Request) {
	actor, _ := auth.UserFromContext(request.Context())
	view, err := handler.service.Overview(request.Context(), actor)
	if err != nil {
		if errors.Is(err, learning.ErrForbidden) {
			writeError(writer, request, http.StatusForbidden, "forbidden", "仅学生可以查看智能学习概况")
			return
		}
		writeInternalError(writer, request)
		return
	}
	writeJSON(writer, http.StatusOK, view)
}

func (handler learningHandler) updateGoal(writer http.ResponseWriter, request *http.Request) {
	var input struct {
		Goal string `json:"goal"`
	}
	if !decodeJSON(writer, request, &input) {
		return
	}
	actor, _ := auth.UserFromContext(request.Context())
	profile, err := handler.service.UpdateGoal(request.Context(), actor, input.Goal)
	if err != nil {
		switch {
		case errors.Is(err, learning.ErrForbidden):
			writeError(writer, request, http.StatusForbidden, "forbidden", "仅学生可以更新学习目标")
		case errors.Is(err, learning.ErrInvalidGoal):
			writeError(writer, request, http.StatusBadRequest, "invalid_goal", "请输入 1 至 60 个字符的学习目标")
		default:
			writeInternalError(writer, request)
		}
		return
	}
	if handler.wakeProfile != nil {
		handler.wakeProfile()
	}
	writeJSON(writer, http.StatusOK, profile)
}

func (handler learningHandler) knowledgePointChallenges(writer http.ResponseWriter, request *http.Request) {
	actor, _ := auth.UserFromContext(request.Context())
	items, err := handler.service.KnowledgePointChallenges(request.Context(), actor, chi.URLParam(request, "knowledgePointId"))
	if err != nil {
		if errors.Is(err, learning.ErrForbidden) {
			writeError(writer, request, http.StatusForbidden, "forbidden", "仅学生可以查看知识点练习")
			return
		}
		writeInternalError(writer, request)
		return
	}
	writeJSON(writer, http.StatusOK, map[string]any{"items": items})
}
