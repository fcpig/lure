package httpapi

import (
	"errors"
	"net/http"

	"lure.local/server/internal/auth"
	"lure.local/server/internal/submission"
)

type submissionHandler struct{ service *submission.Service }

type createSubmissionRequest struct {
	TrainingChallengeID string `json:"trainingChallengeId,omitempty"`
	ChallengeRevisionID string `json:"challengeRevisionId,omitempty"`
	InstanceID          string `json:"instanceId,omitempty"`
	Flag                string `json:"flag"`
}

func (handler submissionHandler) create(writer http.ResponseWriter, request *http.Request) {
	var input createSubmissionRequest
	if !decodeJSON(writer, request, &input) {
		return
	}
	actor, _ := auth.UserFromContext(request.Context())
	var result submission.Result
	var err error
	switch {
	case input.TrainingChallengeID != "" && input.ChallengeRevisionID == "" && input.InstanceID == "":
		result, err = handler.service.Submit(request.Context(), actor, input.TrainingChallengeID, input.Flag)
	case input.ChallengeRevisionID != "" && input.TrainingChallengeID == "" && input.InstanceID == "":
		result, err = handler.service.Practice(request.Context(), actor, input.ChallengeRevisionID, input.Flag)
	case input.InstanceID != "" && input.TrainingChallengeID == "" && input.ChallengeRevisionID == "":
		result, err = handler.service.PracticeInstance(request.Context(), actor, input.InstanceID, input.Flag)
	default:
		err = submission.ErrInvalidInput
	}
	if err != nil {
		writeSubmissionError(writer, request, err)
		return
	}
	writeJSON(writer, http.StatusCreated, result)
}

func writeSubmissionError(writer http.ResponseWriter, request *http.Request, err error) {
	switch {
	case errors.Is(err, submission.ErrForbidden):
		writeError(writer, request, http.StatusForbidden, "forbidden", "无权提交该题目")
	case errors.Is(err, submission.ErrNotFound):
		writeError(writer, request, http.StatusNotFound, "challenge_not_found", "训练题目不存在")
	case errors.Is(err, submission.ErrConflict):
		writeError(writer, request, http.StatusConflict, "training_closed", "训练不在进行中，无法提交")
	case errors.Is(err, submission.ErrInvalidInput):
		writeError(writer, request, http.StatusBadRequest, "invalid_request", "请提交格式正确的最终 Flag，并且只指定训练题、题库版本或练习环境中的一个")
	case errors.Is(err, submission.ErrMisconfigured):
		writeError(writer, request, http.StatusConflict, "challenge_misconfigured", "题目必须且只能配置一个最终 Flag")
	default:
		writeInternalError(writer, request)
	}
}
