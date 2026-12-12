package httpapi

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"
	"lure.local/server/internal/ai"
	"lure.local/server/internal/auth"
	"lure.local/server/internal/deploymentplan"
	"lure.local/server/internal/model"
)

type aiHandler struct {
	service *ai.Service
}

func (handler aiHandler) createReview(writer http.ResponseWriter, request *http.Request) {
	var input struct {
		ProgressID string `json:"progressId"`
		Force      bool   `json:"force"`
	}
	if !decodeJSON(writer, request, &input) {
		return
	}
	actor, _ := auth.UserFromContext(request.Context())
	report, err := handler.service.RequestReview(request.Context(), actor, input.ProgressID, input.Force)
	if err != nil {
		writeAIError(writer, request, err)
		return
	}
	writeJSON(writer, http.StatusAccepted, report)
}

func (handler aiHandler) createClassAnalysis(writer http.ResponseWriter, request *http.Request) {
	var input struct {
		ClassID    string `json:"classId"`
		TrainingID string `json:"trainingId"`
		Force      bool   `json:"force"`
	}
	if !decodeJSON(writer, request, &input) {
		return
	}
	actor, _ := auth.UserFromContext(request.Context())
	report, err := handler.service.RequestClassAnalysis(request.Context(), actor, input.ClassID, input.TrainingID, input.Force)
	if err != nil {
		writeAIError(writer, request, err)
		return
	}
	writeJSON(writer, http.StatusAccepted, report)
}

func (handler aiHandler) createLearningPlan(writer http.ResponseWriter, request *http.Request) {
	actor, _ := auth.UserFromContext(request.Context())
	report, err := handler.service.RequestLearningPlan(request.Context(), actor)
	if err != nil {
		writeAIError(writer, request, err)
		return
	}
	writeJSON(writer, http.StatusAccepted, report)
}

func (handler aiHandler) chat(writer http.ResponseWriter, request *http.Request) {
	var input struct {
		ConversationID string `json:"conversationId"`
		Message        string `json:"message"`
		File           *struct {
			Name string `json:"name"`
			Text string `json:"text"`
		} `json:"file"`
		Images              []string `json:"images"`
		Channel             string   `json:"channel"`
		Mode                string   `json:"mode"`
		TrainingChallengeID string   `json:"trainingChallengeId"`
		ChallengeRevisionID string   `json:"challengeRevisionId"`
		Bootstrap           bool     `json:"bootstrap"`
		DesktopContext      *struct {
			ApplicationName     string  `json:"applicationName"`
			ApplicationCategory string  `json:"applicationCategory"`
			ScreenChangeLevel   string  `json:"screenChangeLevel"`
			ScreenChangePercent float64 `json:"screenChangePercent"`
		} `json:"desktopContext"`
	}
	if !decodeJSONLimit(writer, request, &input, 13<<20) {
		return
	}
	actor, _ := auth.UserFromContext(request.Context())
	chatInput := ai.ChatInput{
		ConversationID: input.ConversationID, Message: input.Message, Images: input.Images,
		Channel: input.Channel, Mode: input.Mode, TrainingChallengeID: input.TrainingChallengeID, ChallengeRevisionID: input.ChallengeRevisionID,
		Bootstrap: input.Bootstrap,
	}
	if input.DesktopContext != nil {
		chatInput.DesktopContext = &ai.DesktopContext{
			ApplicationName:     input.DesktopContext.ApplicationName,
			ApplicationCategory: input.DesktopContext.ApplicationCategory,
			ScreenChangeLevel:   input.DesktopContext.ScreenChangeLevel,
			ScreenChangePercent: input.DesktopContext.ScreenChangePercent,
		}
	}
	if input.File != nil {
		chatInput.FileName = input.File.Name
		chatInput.FileText = input.File.Text
	}
	if strings.Contains(request.Header.Get("Accept"), "application/x-ndjson") {
		handler.streamChat(writer, request, actor, chatInput)
		return
	}
	turn, err := handler.service.ChatWithContext(request.Context(), actor, chatInput)
	if err != nil {
		writeChatError(writer, request, err)
		return
	}
	writeJSON(writer, http.StatusOK, turn)
}

type chatStreamEvent struct {
	Type   string         `json:"type"`
	Delta  string         `json:"delta,omitempty"`
	Turn   *ai.ChatTurn   `json:"turn,omitempty"`
	Error  *ErrorResponse `json:"error,omitempty"`
	Status int            `json:"status,omitempty"`
}

func (handler aiHandler) streamChat(writer http.ResponseWriter, request *http.Request, actor model.User, input ai.ChatInput) {
	started := false
	encoder := json.NewEncoder(writer)
	flush := func() error { return http.NewResponseController(writer).Flush() }
	start := func() {
		if started {
			return
		}
		writer.Header().Set("Content-Type", "application/x-ndjson; charset=utf-8")
		writer.Header().Set("Cache-Control", "no-store")
		writer.Header().Set("X-Accel-Buffering", "no")
		writer.WriteHeader(http.StatusOK)
		started = true
	}

	turn, err := handler.service.ChatWithContextStream(request.Context(), actor, input, func(delta string) error {
		start()
		if err := encoder.Encode(chatStreamEvent{Type: "delta", Delta: delta}); err != nil {
			return err
		}
		return flush()
	})
	if err != nil {
		if request.Context().Err() != nil {
			return
		}
		if !started {
			writeChatError(writer, request, err)
			return
		}
		status, payload := chatErrorResponse(request, err)
		_ = encoder.Encode(chatStreamEvent{Type: "error", Error: &payload, Status: status})
		_ = flush()
		return
	}
	start()
	_ = encoder.Encode(chatStreamEvent{Type: "done", Turn: &turn})
	_ = flush()
}

func (handler aiHandler) generateQuestion(writer http.ResponseWriter, request *http.Request) {
	var input struct {
		Requirement string `json:"requirement"`
	}
	if !decodeJSONLimit(writer, request, &input, 1<<20) {
		return
	}
	actor, _ := auth.UserFromContext(request.Context())
	artifact, err := handler.service.GenerateQuestionArtifact(request.Context(), actor, ai.QuestionGenerationInput{Requirement: input.Requirement})
	if err != nil {
		writeQuestionGenerationError(writer, request, err)
		return
	}
	writeJSON(writer, http.StatusOK, artifact)
}

func (handler aiHandler) createKnowledgeSource(writer http.ResponseWriter, request *http.Request) {
	var input struct {
		Name    string `json:"name"`
		Content string `json:"content"`
	}
	if !decodeJSONLimit(writer, request, &input, 1<<20) {
		return
	}
	actor, _ := auth.UserFromContext(request.Context())
	source, err := handler.service.CreateKnowledgeSource(request.Context(), actor, input.Name, input.Content)
	if err != nil {
		writeQuestionAuthoringError(writer, request, err)
		return
	}
	writeJSON(writer, http.StatusCreated, source)
}

func (handler aiHandler) deployQuestion(writer http.ResponseWriter, request *http.Request) {
	var input struct {
		DeploymentID string               `json:"deploymentId"`
		Title        string               `json:"title"`
		FileName     string               `json:"fileName"`
		Language     string               `json:"language"`
		Summary      string               `json:"summary"`
		Requirement  string               `json:"requirement"`
		Content      string               `json:"content"`
		Sources      []ai.QuestionSource  `json:"sources"`
		Deployment   *deploymentplan.Plan `json:"deployment"`
	}
	if !decodeJSONLimit(writer, request, &input, 2<<20) {
		return
	}
	actor, _ := auth.UserFromContext(request.Context())
	deployed, err := handler.service.DeployQuestion(request.Context(), actor, ai.QuestionDeploymentInput{
		DeploymentID: input.DeploymentID,
		Title:        input.Title, FileName: input.FileName, Language: input.Language, Summary: input.Summary,
		Requirement: input.Requirement, Content: input.Content, Sources: input.Sources, Deployment: input.Deployment,
	})
	if err != nil {
		writeQuestionAuthoringError(writer, request, err)
		return
	}
	writeJSON(writer, http.StatusCreated, deployed)
}

func (handler aiHandler) listConversations(writer http.ResponseWriter, request *http.Request) {
	actor, _ := auth.UserFromContext(request.Context())
	items, err := handler.service.ListConversations(request.Context(), actor)
	if err != nil {
		writeChatError(writer, request, err)
		return
	}
	writeJSON(writer, http.StatusOK, map[string]any{"items": items})
}

func (handler aiHandler) getConversation(writer http.ResponseWriter, request *http.Request) {
	actor, _ := auth.UserFromContext(request.Context())
	view, err := handler.service.GetConversation(request.Context(), actor, chi.URLParam(request, "conversationId"))
	if err != nil {
		writeChatError(writer, request, err)
		return
	}
	writeJSON(writer, http.StatusOK, view)
}

func (handler aiHandler) deleteConversation(writer http.ResponseWriter, request *http.Request) {
	actor, _ := auth.UserFromContext(request.Context())
	if err := handler.service.DeleteConversation(request.Context(), actor, chi.URLParam(request, "conversationId")); err != nil {
		writeChatError(writer, request, err)
		return
	}
	writer.WriteHeader(http.StatusNoContent)
}

func (handler aiHandler) getReport(writer http.ResponseWriter, request *http.Request) {
	actor, _ := auth.UserFromContext(request.Context())
	report, err := handler.service.GetReport(request.Context(), actor, chi.URLParam(request, "aiReportId"))
	if err != nil {
		writeAIError(writer, request, err)
		return
	}
	writeJSON(writer, http.StatusOK, report)
}

func (handler aiHandler) listReports(writer http.ResponseWriter, request *http.Request) {
	kind := request.URL.Query().Get("kind")
	subjectID := request.URL.Query().Get("subjectId")
	if kind == "" || subjectID == "" {
		writeError(writer, request, http.StatusBadRequest, "invalid_request", "缺少 kind 或 subjectId 查询参数")
		return
	}
	actor, _ := auth.UserFromContext(request.Context())
	reports, err := handler.service.ListReports(request.Context(), actor, kind, subjectID)
	if err != nil {
		writeAIError(writer, request, err)
		return
	}
	writeJSON(writer, http.StatusOK, map[string]any{"items": reports})
}

func writeAIError(writer http.ResponseWriter, request *http.Request, err error) {
	switch {
	case errors.Is(err, ai.ErrDisabled):
		writeError(writer, request, http.StatusServiceUnavailable, "ai_disabled", "AI 功能未启用或模型服务尚未配置")
	case errors.Is(err, ai.ErrConfiguration):
		writeError(writer, request, http.StatusServiceUnavailable, "ai_misconfigured", "AI 配置无效，请检查 AI_ENABLED、AI_API_BASE_URL、AI_API_KEY 和 AI_MODEL")
	case errors.Is(err, ai.ErrForbidden):
		writeError(writer, request, http.StatusForbidden, "forbidden", "无权访问该 AI 报告")
	case errors.Is(err, ai.ErrNotFound):
		writeError(writer, request, http.StatusNotFound, "not_found", "目标记录不存在")
	case errors.Is(err, ai.ErrInvalidInput):
		writeError(writer, request, http.StatusBadRequest, "invalid_request", "仅完成题目后才能生成 AI 复盘")
	case errors.Is(err, ai.ErrRateLimited):
		writeError(writer, request, http.StatusTooManyRequests, "rate_limited", "重新生成过于频繁，请稍后再试")
	case errors.Is(err, ai.ErrDailyLimit):
		writeError(writer, request, http.StatusTooManyRequests, "daily_limit", "今日提升方案已经生成，请明天再来")
	case errors.Is(err, ai.ErrInsufficientEvidence):
		writeError(writer, request, http.StatusBadRequest, "insufficient_evidence", "当前班级或训练数据不足，至少需要一名学生产生训练记录后才能生成分析")
	default:
		writeInternalError(writer, request)
	}
}

func writeChatError(writer http.ResponseWriter, request *http.Request, err error) {
	status, payload := chatErrorResponse(request, err)
	writeJSON(writer, status, payload)
}

func chatErrorResponse(request *http.Request, err error) (int, ErrorResponse) {
	requestID := middleware.GetReqID(request.Context())
	var inputErr *ai.ChatInputError
	switch {
	case errors.Is(err, ai.ErrDisabled):
		return http.StatusServiceUnavailable, ErrorResponse{Code: "ai_disabled", Message: "AI 功能未启用或模型服务尚未配置", RequestID: requestID}
	case errors.Is(err, ai.ErrConfiguration):
		return http.StatusServiceUnavailable, ErrorResponse{Code: "ai_misconfigured", Message: "AI 配置无效，请检查 AI_ENABLED、AI_API_BASE_URL、AI_API_KEY 和 AI_MODEL", RequestID: requestID}
	case errors.Is(err, ai.ErrForbidden):
		return http.StatusForbidden, ErrorResponse{Code: "forbidden", Message: "无权访问该 AI 会话", RequestID: requestID}
	case errors.Is(err, ai.ErrNotFound):
		return http.StatusNotFound, ErrorResponse{Code: "not_found", Message: "会话不存在或已被删除", RequestID: requestID}
	case errors.As(err, &inputErr):
		code, message := chatInputErrorResponse(inputErr.Reason)
		return http.StatusBadRequest, ErrorResponse{Code: code, Message: message, RequestID: requestID}
	case errors.Is(err, ai.ErrInvalidInput):
		return http.StatusBadRequest, ErrorResponse{Code: "invalid_request", Message: "消息、会话来源或附件不符合要求", RequestID: requestID}
	case errors.Is(err, ai.ErrRateLimited):
		return http.StatusTooManyRequests, ErrorResponse{Code: "rate_limited", Message: "提问过于频繁，请稍后再试", RequestID: requestID}
	case errors.Is(err, ai.ErrChatCallFailed):
		return providerChatErrorResponse(requestID, err)
	default:
		return http.StatusInternalServerError, ErrorResponse{Code: "internal_error", Message: "服务暂时不可用", RequestID: requestID}
	}
}

func chatInputErrorResponse(reason string) (string, string) {
	switch reason {
	case "image":
		return "invalid_image", "截图格式无效、损坏或体积过大，请重新选择较小区域"
	case "message":
		return "invalid_message", "请输入 1 至 350 个字符的问题"
	case "conversation", "challenge_context", "bootstrap":
		return "invalid_conversation_context", "当前题目或会话已变化，请重新打开 LittleLure 后发送"
	case "desktop_context":
		return "invalid_desktop_context", "当前屏幕信息无效，请重新截图后发送"
	case "mode", "channel":
		return "invalid_chat_source", "LittleLure 请求来源无效，请重新打开助手"
	default:
		return "invalid_request", "请求格式不符合要求，请检查内容后重试"
	}
}

func writeProviderChatError(writer http.ResponseWriter, request *http.Request, err error) {
	status, payload := providerChatErrorResponse(middleware.GetReqID(request.Context()), err)
	writeJSON(writer, status, payload)
}

func providerChatErrorResponse(requestID string, err error) (int, ErrorResponse) {
	var providerErr *ai.ProviderError
	if !errors.As(err, &providerErr) {
		return http.StatusBadGateway, ErrorResponse{Code: "ai_call_failed", Message: "AI 服务调用失败，请稍后重试", RequestID: requestID}
	}
	switch providerErr.Kind {
	case ai.ProviderFailureTimeout:
		return http.StatusGatewayTimeout, ErrorResponse{Code: "ai_timeout", Message: "AI 服务响应超过 80 秒，请稍后重试", RequestID: requestID}
	case ai.ProviderFailureAuth:
		return http.StatusBadGateway, ErrorResponse{Code: "ai_provider_auth_failed", Message: "AI 服务未接受 API 密钥，请联系管理员检查服务器环境变量", RequestID: requestID}
	case ai.ProviderFailureEndpoint:
		return http.StatusBadGateway, ErrorResponse{Code: "ai_provider_endpoint_not_found", Message: "AI 服务地址不存在，请填写完整的 OpenAI 兼容 chat/completions 地址", RequestID: requestID}
	case ai.ProviderFailureRequest:
		return http.StatusBadGateway, ErrorResponse{Code: "ai_provider_invalid_request", Message: "AI 服务不接受该模型请求；请确认服务支持 OpenAI 兼容的 chat/completions 协议", RequestID: requestID}
	case ai.ProviderFailureRateLimit:
		return http.StatusTooManyRequests, ErrorResponse{Code: "ai_provider_rate_limited", Message: "AI 服务当前繁忙，请稍后重试", RequestID: requestID}
	case ai.ProviderFailureUpstream:
		return http.StatusBadGateway, ErrorResponse{Code: "ai_provider_unavailable", Message: "AI 服务暂时不可用，请稍后重试", RequestID: requestID}
	case ai.ProviderFailureNetwork:
		return http.StatusBadGateway, ErrorResponse{Code: "ai_provider_network", Message: "连接 AI 服务失败，请稍后重试", RequestID: requestID}
	default:
		return http.StatusBadGateway, ErrorResponse{Code: "ai_provider_rejected", Message: "AI 服务拒绝了本次请求，请联系管理员检查服务器环境变量", RequestID: requestID}
	}
}

func writeQuestionGenerationError(writer http.ResponseWriter, request *http.Request, err error) {
	switch {
	case errors.Is(err, ai.ErrDisabled):
		writeError(writer, request, http.StatusServiceUnavailable, "ai_disabled", "AI 功能未启用或模型服务尚未配置")
	case errors.Is(err, ai.ErrConfiguration):
		writeError(writer, request, http.StatusServiceUnavailable, "ai_misconfigured", "AI 配置无效，请检查 AI_ENABLED、AI_API_BASE_URL、AI_API_KEY 和 AI_MODEL")
	case errors.Is(err, ai.ErrForbidden):
		writeError(writer, request, http.StatusForbidden, "forbidden", "无权生成题目")
	case errors.Is(err, ai.ErrInvalidInput):
		writeError(writer, request, http.StatusBadRequest, "invalid_request", "请输入 1 至 2,000 字的题目要求，并检查附件内容")
	case errors.Is(err, ai.ErrRateLimited):
		writeError(writer, request, http.StatusTooManyRequests, "rate_limited", "生成过于频繁，请稍后再试")
	case errors.Is(err, ai.ErrChatCallFailed):
		writeProviderChatError(writer, request, err)
	default:
		writeInternalError(writer, request)
	}
}

func writeQuestionAuthoringError(writer http.ResponseWriter, request *http.Request, err error) {
	switch {
	case errors.Is(err, ai.ErrForbidden):
		writeError(writer, request, http.StatusForbidden, "forbidden", "无权部署题目或管理知识库")
	case errors.Is(err, ai.ErrNotFound):
		writeError(writer, request, http.StatusNotFound, "not_found", "知识库资料不存在或无权访问")
	case errors.Is(err, ai.ErrInvalidInput):
		writeError(writer, request, http.StatusBadRequest, "invalid_request", "资料或题目格式不正确，请重新生成后再试")
	default:
		writeInternalError(writer, request)
	}
}
