package httpapi

import (
	"errors"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"
	"lure.local/server/internal/auth"
	"lure.local/server/internal/training"
)

type trainingHandler struct{ service *training.Service }

type trainingRequest struct {
	Title             string     `json:"title"`
	Description       string     `json:"description"`
	LearningObjective string     `json:"learningObjective"`
	OpenAt            *time.Time `json:"openAt"`
	Deadline          *time.Time `json:"deadline"`
	Status            string     `json:"status"`
}

func (handler trainingHandler) list(writer http.ResponseWriter, request *http.Request) {
	actor, _ := auth.UserFromContext(request.Context())
	items, err := handler.service.List(request.Context(), actor, request.URL.Query().Get("classId"))
	if err != nil {
		writeTrainingError(writer, request, err)
		return
	}
	writeJSON(writer, http.StatusOK, map[string]any{"items": items})
}

func (handler trainingHandler) get(writer http.ResponseWriter, request *http.Request) {
	actor, _ := auth.UserFromContext(request.Context())
	item, err := handler.service.Get(request.Context(), actor, chi.URLParam(request, "trainingId"))
	if err != nil {
		writeTrainingError(writer, request, err)
		return
	}
	writeJSON(writer, http.StatusOK, item)
}

func (handler trainingHandler) create(writer http.ResponseWriter, request *http.Request) {
	var input trainingRequest
	if !decodeJSON(writer, request, &input) {
		return
	}
	actor, _ := auth.UserFromContext(request.Context())
	item, err := handler.service.Create(request.Context(), actor, chi.URLParam(request, "classId"), training.Input{
		Title: input.Title, Description: input.Description, LearningObjective: input.LearningObjective, OpenAt: input.OpenAt, Deadline: input.Deadline, Status: input.Status,
	})
	if err != nil {
		writeTrainingError(writer, request, err)
		return
	}
	writeJSON(writer, http.StatusCreated, item)
}

func (handler trainingHandler) update(writer http.ResponseWriter, request *http.Request) {
	var input trainingRequest
	if !decodeJSON(writer, request, &input) {
		return
	}
	actor, _ := auth.UserFromContext(request.Context())
	err := handler.service.Update(request.Context(), actor, chi.URLParam(request, "trainingId"), training.Input{
		Title: input.Title, Description: input.Description, LearningObjective: input.LearningObjective, OpenAt: input.OpenAt, Deadline: input.Deadline, Status: input.Status,
	})
	if err != nil {
		writeTrainingError(writer, request, err)
		return
	}
	writer.WriteHeader(http.StatusNoContent)
}

func (handler trainingHandler) listChallenges(writer http.ResponseWriter, request *http.Request) {
	actor, _ := auth.UserFromContext(request.Context())
	items, err := handler.service.ListChallenges(request.Context(), actor, chi.URLParam(request, "trainingId"))
	if err != nil {
		writeTrainingError(writer, request, err)
		return
	}
	writeJSON(writer, http.StatusOK, map[string]any{"items": items})
}

type addTrainingChallengeRequest struct {
	ChallengeID string `json:"challengeId"`
	Position    int    `json:"position,omitempty"`
}

func (handler trainingHandler) addChallenge(writer http.ResponseWriter, request *http.Request) {
	var input addTrainingChallengeRequest
	if !decodeJSON(writer, request, &input) {
		return
	}
	actor, _ := auth.UserFromContext(request.Context())
	item, err := handler.service.AddChallenge(request.Context(), actor,
		chi.URLParam(request, "trainingId"), input.ChallengeID, input.Position)
	if err != nil {
		writeTrainingError(writer, request, err)
		return
	}
	writeJSON(writer, http.StatusCreated, item)
}

type updateTrainingChallengeRequest struct {
	Position          *int      `json:"position,omitempty"`
	KnowledgePointIDs *[]string `json:"knowledgePointIds,omitempty"`
}

func (handler trainingHandler) updateChallenge(writer http.ResponseWriter, request *http.Request) {
	var input updateTrainingChallengeRequest
	if !decodeJSON(writer, request, &input) {
		return
	}
	actor, _ := auth.UserFromContext(request.Context())
	err := handler.service.UpdateChallenge(request.Context(), actor,
		chi.URLParam(request, "trainingId"), chi.URLParam(request, "trainingChallengeId"), input.Position, input.KnowledgePointIDs)
	if err != nil {
		writeTrainingError(writer, request, err)
		return
	}
	writer.WriteHeader(http.StatusNoContent)
}

func (handler trainingHandler) removeChallenge(writer http.ResponseWriter, request *http.Request) {
	actor, _ := auth.UserFromContext(request.Context())
	err := handler.service.RemoveChallenge(request.Context(), actor,
		chi.URLParam(request, "trainingId"), chi.URLParam(request, "trainingChallengeId"))
	if err != nil {
		writeTrainingError(writer, request, err)
		return
	}
	writer.WriteHeader(http.StatusNoContent)
}

func writeTrainingError(writer http.ResponseWriter, request *http.Request, err error) {
	switch {
	case errors.Is(err, training.ErrInvalidInput):
		writeError(writer, request, http.StatusBadRequest, "invalid_request", "训练任务信息不符合要求")
	case errors.Is(err, training.ErrForbidden):
		writeError(writer, request, http.StatusForbidden, "forbidden", "无权访问该训练任务")
	case errors.Is(err, training.ErrNotFound):
		writeError(writer, request, http.StatusNotFound, "training_not_found", "训练任务不存在")
	case errors.Is(err, training.ErrArchived):
		writeError(writer, request, http.StatusConflict, "class_archived", "班级已归档，仅可查看历史记录")
	case errors.Is(err, training.ErrConflict):
		writeError(writer, request, http.StatusConflict, "training_conflict", "题目未发布、已在训练中或已有学生进度")
	default:
		writeInternalError(writer, request)
	}
}
