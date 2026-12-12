package httpapi

import (
	"errors"
	"net/http"

	"github.com/go-chi/chi/v5"
	"lure.local/server/internal/auth"
	"lure.local/server/internal/challenge"
)

type challengeHandler struct{ service *challenge.Service }

func (handler challengeHandler) listDocker(writer http.ResponseWriter, request *http.Request) {
	actor, _ := auth.UserFromContext(request.Context())
	items, err := handler.service.ListDocker(request.Context(), actor)
	if err != nil {
		writeChallengeError(writer, request, err)
		return
	}
	writeJSON(writer, http.StatusOK, map[string]any{"items": items})
}

func (handler challengeHandler) createDocker(writer http.ResponseWriter, request *http.Request) {
	var input challenge.DockerChallengeInput
	if !decodeJSONLimit(writer, request, &input, 64<<10) {
		return
	}
	actor, _ := auth.UserFromContext(request.Context())
	item, err := handler.service.CreateDocker(request.Context(), actor, input)
	if err != nil {
		writeChallengeError(writer, request, err)
		return
	}
	writeJSON(writer, http.StatusCreated, item)
}

func (handler challengeHandler) updateDocker(writer http.ResponseWriter, request *http.Request) {
	var input challenge.DockerChallengeInput
	if !decodeJSONLimit(writer, request, &input, 64<<10) {
		return
	}
	actor, _ := auth.UserFromContext(request.Context())
	item, err := handler.service.UpdateDocker(request.Context(), actor, chi.URLParam(request, "challengeId"), input)
	if err != nil {
		writeChallengeError(writer, request, err)
		return
	}
	writeJSON(writer, http.StatusOK, item)
}

func (handler challengeHandler) publishDocker(writer http.ResponseWriter, request *http.Request) {
	actor, _ := auth.UserFromContext(request.Context())
	item, err := handler.service.PublishDocker(request.Context(), actor, chi.URLParam(request, "challengeId"))
	if err != nil {
		writeChallengeError(writer, request, err)
		return
	}
	writeJSON(writer, http.StatusOK, item)
}

func (handler challengeHandler) list(writer http.ResponseWriter, request *http.Request) {
	actor, _ := auth.UserFromContext(request.Context())
	items, err := handler.service.List(request.Context(), actor)
	if err != nil {
		writeChallengeError(writer, request, err)
		return
	}
	writeJSON(writer, http.StatusOK, map[string]any{"items": items})
}

func (handler challengeHandler) get(writer http.ResponseWriter, request *http.Request) {
	actor, _ := auth.UserFromContext(request.Context())
	detail, err := handler.service.Get(request.Context(), actor, chi.URLParam(request, "challengeId"))
	if err != nil {
		writeChallengeError(writer, request, err)
		return
	}
	writeJSON(writer, http.StatusOK, detail)
}

func (handler challengeHandler) delete(writer http.ResponseWriter, request *http.Request) {
	actor, _ := auth.UserFromContext(request.Context())
	if err := handler.service.Delete(request.Context(), actor, chi.URLParam(request, "challengeId")); err != nil {
		writeChallengeError(writer, request, err)
		return
	}
	writer.WriteHeader(http.StatusNoContent)
}

func writeChallengeError(writer http.ResponseWriter, request *http.Request, err error) {
	switch {
	case errors.Is(err, challenge.ErrInvalidInput):
		writeError(writer, request, http.StatusBadRequest, "invalid_challenge", "请补齐题目、镜像和教学路线图；镜像必须使用 @sha256: 摘要，解题步骤应为 1–3 个含完成证据的动作，且不得写入 Flag")
	case errors.Is(err, challenge.ErrForbidden):
		writeError(writer, request, http.StatusForbidden, "forbidden", "没有权限操作该题目；系统题目不可删除")
	case errors.Is(err, challenge.ErrNotFound):
		writeError(writer, request, http.StatusNotFound, "not_found", "题目不存在")
	case errors.Is(err, challenge.ErrConflict):
		writeError(writer, request, http.StatusConflict, "challenge_in_use", "题目正在题单中使用或仍有运行环境，请先移出题单并关闭环境")
	case errors.Is(err, challenge.ErrTestRequired):
		writeError(writer, request, http.StatusConflict, "challenge_test_required", "请先启动并确认测试环境正常，再发布题目")
	default:
		writeInternalError(writer, request)
	}
}
