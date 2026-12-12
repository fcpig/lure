package ai

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

const (
	maxAPIResponseBytes = 1 << 20
	// maxModelInputRunes is the hard, shared character budget for all textual
	// content sent in one model request, including the system prompt and
	// serialized context. Images are bounded separately to one item per request.
	// Keep this below the provider's larger token window so malformed or
	// provider-specific tokenization cannot turn a request into an oversized one.
	maxModelInputRunes      = 16_000
	modelContextTokenBudget = 20_000
	modelImageTokenReserve  = 1024
)

type ProviderFailureKind string

const (
	ProviderFailureTimeout   ProviderFailureKind = "timeout"
	ProviderFailureNetwork   ProviderFailureKind = "network"
	ProviderFailureRateLimit ProviderFailureKind = "rate_limit"
	ProviderFailureUpstream  ProviderFailureKind = "upstream"
	ProviderFailureAuth      ProviderFailureKind = "authentication"
	ProviderFailureEndpoint  ProviderFailureKind = "endpoint"
	ProviderFailureRequest   ProviderFailureKind = "invalid_request"
	ProviderFailureRejected  ProviderFailureKind = "rejected"
	ProviderFailureProtocol  ProviderFailureKind = "protocol"
)

// ProviderError preserves a safe classification for callers and logs without
// returning the provider's response body to platform users.
type ProviderError struct {
	Kind       ProviderFailureKind
	StatusCode int
	Err        error
}

func (err *ProviderError) Error() string {
	if err.StatusCode != 0 {
		return fmt.Sprintf("ai provider %s failure (HTTP %d): %v", err.Kind, err.StatusCode, err.Err)
	}
	return fmt.Sprintf("ai provider %s failure: %v", err.Kind, err.Err)
}

func (err *ProviderError) Unwrap() error { return err.Err }

func (err *ProviderError) Retryable() bool {
	return err.Kind == ProviderFailureUpstream && err.StatusCode >= 502
}

func ProviderFailureKindOf(err error) ProviderFailureKind {
	var providerErr *ProviderError
	if errors.As(err, &providerErr) {
		return providerErr.Kind
	}
	return ProviderFailureProtocol
}

// GenerationRequest is the internal, vendor-neutral task description. The
// APIClient translates it into an OpenAI-compatible chat completion call:
// SystemPrompt becomes the system message, Prompt the user text, and Images
// are appended as image_url content parts. Task stays an internal identifier
// and is not sent to the model service.
type GenerationRequest struct {
	Task         string   `json:"task"`
	Model        string   `json:"model,omitempty"`
	SystemPrompt string   `json:"systemPrompt"`
	Prompt       string   `json:"prompt"`
	Images       []string `json:"images,omitempty"`
	MaxTokens    int      `json:"maxTokens,omitempty"`
	// DisableThinking is applied only when the configured provider and model
	// explicitly support the switch. This keeps strict OpenAI-compatible
	// endpoints from receiving a vendor-only field.
	DisableThinking bool `json:"disableThinking,omitempty"`
}

type GenerationResponse struct {
	Content      string `json:"content"`
	ModelVersion string `json:"modelVersion,omitempty"`
}

// openAI wire types mirror the /v1/chat/completions contract the
// self-hosted model service speaks.

type openAIChatMessage struct {
	Role    string `json:"role"`
	Content any    `json:"content"` // plain string or []openAIContentPart
}

type openAIContentPart struct {
	Type     string          `json:"type"` // "text" | "image_url"
	Text     string          `json:"text,omitempty"`
	ImageURL *openAIImageURL `json:"image_url,omitempty"`
}

type openAIImageURL struct {
	URL string `json:"url"`
}

type openAIChatRequest struct {
	Model          string              `json:"model"`
	Messages       []openAIChatMessage `json:"messages"`
	Stream         bool                `json:"stream"`
	MaxTokens      int                 `json:"max_tokens,omitempty"`
	EnableThinking *bool               `json:"enable_thinking,omitempty"`
}

type openAIChatResponse struct {
	Model   string `json:"model"`
	Choices []struct {
		Message struct {
			Content string `json:"content"`
		} `json:"message"`
	} `json:"choices"`
	Error *struct {
		Message string `json:"message"`
	} `json:"error,omitempty"`
}

type ModelClient interface {
	Generate(context.Context, GenerationRequest) (GenerationResponse, error)
}

// StreamingModelClient is implemented by providers that can deliver chat
// completion text incrementally. Other ModelClient implementations continue
// to work and are emitted as one complete chunk by the service.
type StreamingModelClient interface {
	GenerateStream(context.Context, GenerationRequest, func(string) error) (GenerationResponse, error)
}

type ClientFactory func(context.Context, Settings) (ModelClient, error)

type APIClient struct {
	endpoint string
	apiKey   string
	client   *http.Client
}

// APIClientFactory creates a standard-library HTTP client for the configured
// OpenAI-compatible model endpoint. APIBaseURL is the complete chat completion
// URL (for example https://model.internal/v1/chat/completions); no provider
// path is appended.
func APIClientFactory(_ context.Context, settings Settings) (ModelClient, error) {
	endpoint := strings.TrimSpace(settings.APIBaseURL)
	if endpoint == "" {
		return nil, errors.New("ai api url is not configured")
	}
	return &APIClient{endpoint: endpoint, apiKey: strings.TrimSpace(settings.APIKey), client: http.DefaultClient}, nil
}

func buildOpenAIMessages(input GenerationRequest) []openAIChatMessage {
	messages := []openAIChatMessage{{Role: "system", Content: input.SystemPrompt}}
	if len(input.Images) == 0 {
		messages = append(messages, openAIChatMessage{Role: "user", Content: input.Prompt})
		return messages
	}
	parts := make([]openAIContentPart, 0, len(input.Images)+1)
	parts = append(parts, openAIContentPart{Type: "text", Text: input.Prompt})
	for _, image := range input.Images {
		parts = append(parts, openAIContentPart{Type: "image_url", ImageURL: &openAIImageURL{URL: image}})
	}
	messages = append(messages, openAIChatMessage{Role: "user", Content: parts})
	return messages
}

func (client *APIClient) Generate(ctx context.Context, input GenerationRequest) (GenerationResponse, error) {
	if err := validateGenerationRequest(input); err != nil {
		return GenerationResponse{}, &ProviderError{Kind: ProviderFailureRequest, Err: err}
	}
	requestPayload := openAIChatRequest{
		Model: input.Model, Messages: buildOpenAIMessages(input), Stream: false, MaxTokens: input.MaxTokens,
	}
	if input.DisableThinking && supportsNonThinkingMode(client.endpoint, input.Model) {
		disabled := false
		requestPayload.EnableThinking = &disabled
	}
	payload, err := json.Marshal(requestPayload)
	if err != nil {
		return GenerationResponse{}, fmt.Errorf("encode ai request: %w", err)
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, client.endpoint, bytes.NewReader(payload))
	if err != nil {
		return GenerationResponse{}, fmt.Errorf("create ai request: %w", err)
	}
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Accept", "application/json")
	if client.apiKey != "" {
		request.Header.Set("Authorization", "Bearer "+client.apiKey)
	}

	response, err := client.client.Do(request)
	if err != nil {
		kind := ProviderFailureNetwork
		if errors.Is(ctx.Err(), context.DeadlineExceeded) || errors.Is(err, context.DeadlineExceeded) {
			kind = ProviderFailureTimeout
		}
		return GenerationResponse{}, &ProviderError{Kind: kind, Err: fmt.Errorf("call ai api: %w", err)}
	}
	defer response.Body.Close()
	if response.StatusCode < http.StatusOK || response.StatusCode >= http.StatusMultipleChoices {
		body, readErr := io.ReadAll(io.LimitReader(response.Body, 512))
		if readErr == nil && len(strings.TrimSpace(string(body))) > 0 {
			return GenerationResponse{}, providerStatusError(response.StatusCode, fmt.Errorf("ai api returned status %d: %s", response.StatusCode, strings.TrimSpace(string(body))))
		}
		return GenerationResponse{}, providerStatusError(response.StatusCode, fmt.Errorf("ai api returned status %d", response.StatusCode))
	}

	limited := io.LimitReader(response.Body, maxAPIResponseBytes+1)
	body, err := io.ReadAll(limited)
	if err != nil {
		return GenerationResponse{}, &ProviderError{Kind: ProviderFailureProtocol, Err: fmt.Errorf("read ai response: %w", err)}
	}
	if len(body) > maxAPIResponseBytes {
		return GenerationResponse{}, &ProviderError{Kind: ProviderFailureProtocol, Err: errors.New("ai api response is too large")}
	}
	var result openAIChatResponse
	if err := json.Unmarshal(body, &result); err != nil {
		return GenerationResponse{}, &ProviderError{Kind: ProviderFailureProtocol, Err: fmt.Errorf("decode ai response: %w", err)}
	}
	if result.Error != nil && result.Error.Message != "" {
		return GenerationResponse{}, &ProviderError{Kind: ProviderFailureRejected, Err: fmt.Errorf("ai api error: %s", result.Error.Message)}
	}
	if len(result.Choices) == 0 {
		return GenerationResponse{}, &ProviderError{Kind: ProviderFailureProtocol, Err: errors.New("ai api returned no choices")}
	}
	return GenerationResponse{Content: result.Choices[0].Message.Content, ModelVersion: result.Model}, nil
}

type openAIChatStreamResponse struct {
	Model   string `json:"model"`
	Choices []struct {
		Delta struct {
			Content string `json:"content"`
		} `json:"delta"`
	} `json:"choices"`
	Error *struct {
		Message string `json:"message"`
	} `json:"error,omitempty"`
}

// GenerateStream consumes the OpenAI-compatible SSE response while keeping
// the same request validation and safe provider error classification as
// Generate. The returned Content is the complete text for persistence.
func (client *APIClient) GenerateStream(ctx context.Context, input GenerationRequest, onDelta func(string) error) (GenerationResponse, error) {
	if err := validateGenerationRequest(input); err != nil {
		return GenerationResponse{}, &ProviderError{Kind: ProviderFailureRequest, Err: err}
	}
	requestPayload := openAIChatRequest{
		Model: input.Model, Messages: buildOpenAIMessages(input), Stream: true, MaxTokens: input.MaxTokens,
	}
	if input.DisableThinking && supportsNonThinkingMode(client.endpoint, input.Model) {
		disabled := false
		requestPayload.EnableThinking = &disabled
	}
	payload, err := json.Marshal(requestPayload)
	if err != nil {
		return GenerationResponse{}, fmt.Errorf("encode ai request: %w", err)
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, client.endpoint, bytes.NewReader(payload))
	if err != nil {
		return GenerationResponse{}, fmt.Errorf("create ai request: %w", err)
	}
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Accept", "text/event-stream")
	if client.apiKey != "" {
		request.Header.Set("Authorization", "Bearer "+client.apiKey)
	}

	response, err := client.client.Do(request)
	if err != nil {
		kind := ProviderFailureNetwork
		if errors.Is(ctx.Err(), context.DeadlineExceeded) || errors.Is(err, context.DeadlineExceeded) {
			kind = ProviderFailureTimeout
		}
		return GenerationResponse{}, &ProviderError{Kind: kind, Err: fmt.Errorf("call ai api: %w", err)}
	}
	defer response.Body.Close()
	if response.StatusCode < http.StatusOK || response.StatusCode >= http.StatusMultipleChoices {
		body, readErr := io.ReadAll(io.LimitReader(response.Body, 512))
		if readErr == nil && len(strings.TrimSpace(string(body))) > 0 {
			return GenerationResponse{}, providerStatusError(response.StatusCode, fmt.Errorf("ai api returned status %d: %s", response.StatusCode, strings.TrimSpace(string(body))))
		}
		return GenerationResponse{}, providerStatusError(response.StatusCode, fmt.Errorf("ai api returned status %d", response.StatusCode))
	}

	var content strings.Builder
	modelVersion := ""
	doneReceived := false
	scanner := bufio.NewScanner(response.Body)
	scanner.Buffer(make([]byte, 16<<10), maxAPIResponseBytes)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, ":") {
			continue
		}
		if !strings.HasPrefix(line, "data:") {
			return GenerationResponse{}, &ProviderError{Kind: ProviderFailureProtocol, Err: errors.New("ai stream returned a non-SSE line")}
		}
		data := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
		if data == "[DONE]" {
			doneReceived = true
			break
		}
		var event openAIChatStreamResponse
		if err := json.Unmarshal([]byte(data), &event); err != nil {
			return GenerationResponse{}, &ProviderError{Kind: ProviderFailureProtocol, Err: fmt.Errorf("decode ai stream: %w", err)}
		}
		if event.Error != nil && event.Error.Message != "" {
			return GenerationResponse{}, &ProviderError{Kind: ProviderFailureRejected, Err: fmt.Errorf("ai api error: %s", event.Error.Message)}
		}
		if event.Model != "" {
			modelVersion = event.Model
		}
		for _, choice := range event.Choices {
			delta := choice.Delta.Content
			if delta == "" {
				continue
			}
			if content.Len()+len(delta) > maxAPIResponseBytes {
				return GenerationResponse{}, &ProviderError{Kind: ProviderFailureProtocol, Err: errors.New("ai api response is too large")}
			}
			content.WriteString(delta)
			if onDelta != nil {
				if err := onDelta(delta); err != nil {
					return GenerationResponse{}, &ProviderError{Kind: ProviderFailureNetwork, Err: fmt.Errorf("deliver ai stream: %w", err)}
				}
			}
		}
	}
	if err := scanner.Err(); err != nil {
		return GenerationResponse{}, &ProviderError{Kind: ProviderFailureProtocol, Err: fmt.Errorf("read ai stream: %w", err)}
	}
	if !doneReceived {
		return GenerationResponse{}, &ProviderError{Kind: ProviderFailureProtocol, Err: errors.New("ai stream ended before completion")}
	}
	if content.Len() == 0 {
		return GenerationResponse{}, &ProviderError{Kind: ProviderFailureProtocol, Err: errors.New("ai api returned no streamed content")}
	}
	return GenerationResponse{Content: content.String(), ModelVersion: modelVersion}, nil
}

func validateGenerationRequest(input GenerationRequest) error {
	if len(input.Images) > 1 {
		return errors.New("ai request may contain at most one image")
	}
	if len([]rune(input.SystemPrompt))+len([]rune(input.Prompt)) > maxModelInputRunes {
		return fmt.Errorf("ai request text exceeds %d characters", maxModelInputRunes)
	}
	if input.MaxTokens < 0 || input.MaxTokens > 16_384 {
		return errors.New("ai request max tokens is outside the supported range")
	}
	if estimatedTokenCount(input.SystemPrompt)+estimatedTokenCount(input.Prompt)+input.MaxTokens+len(input.Images)*modelImageTokenReserve > modelContextTokenBudget {
		return fmt.Errorf("ai request exceeds the %d token context budget", modelContextTokenBudget)
	}
	return nil
}

// SiliconFlow documents enable_thinking for Qwen 3 and Qwen 3.5 models. Keep
// this extension scoped to that provider/model pair so other compatible APIs
// continue receiving only standard Chat Completions fields.
func supportsNonThinkingMode(endpoint, model string) bool {
	parsed, err := url.Parse(endpoint)
	if err != nil {
		return false
	}
	host := strings.ToLower(parsed.Hostname())
	modelName := strings.ToLower(strings.TrimSpace(model))
	return (host == "siliconflow.cn" || strings.HasSuffix(host, ".siliconflow.cn")) &&
		(strings.HasPrefix(modelName, "qwen/qwen3-") || strings.HasPrefix(modelName, "qwen/qwen3."))
}

func generateOnce(ctx context.Context, client ModelClient, request GenerationRequest) (GenerationResponse, error) {
	if err := validateGenerationRequest(request); err != nil {
		return GenerationResponse{}, &ProviderError{Kind: ProviderFailureRequest, Err: err}
	}
	return client.Generate(ctx, request)
}

func providerStatusError(status int, cause error) error {
	kind := ProviderFailureRejected
	switch {
	case status == http.StatusBadRequest || status == http.StatusUnprocessableEntity:
		kind = ProviderFailureRequest
	case status == http.StatusUnauthorized || status == http.StatusForbidden:
		kind = ProviderFailureAuth
	case status == http.StatusNotFound:
		kind = ProviderFailureEndpoint
	case status == http.StatusTooManyRequests:
		kind = ProviderFailureRateLimit
	case status >= 500:
		kind = ProviderFailureUpstream
	}
	return &ProviderError{Kind: kind, StatusCode: status, Err: cause}
}

// generateWithOneRetry retries only explicit provider gateway failures.
// Network failures and rate limits are deliberately not retried because the
// provider may already have accepted the non-idempotent request, or may have
// instructed the caller to wait longer than this request can safely hold.
func generateWithOneRetry(ctx context.Context, client ModelClient, request GenerationRequest) (GenerationResponse, error) {
	var lastErr error
	for attempt := 0; attempt <= 2; attempt++ {
		response, err := generateOnce(ctx, client, request)
		if err == nil {
			return response, nil
		}
		lastErr = err
		var providerErr *ProviderError
		if !errors.As(err, &providerErr) || !providerErr.Retryable() || attempt == 2 {
			return GenerationResponse{}, err
		}
		timer := time.NewTimer(500 * time.Millisecond)
		select {
		case <-ctx.Done():
			timer.Stop()
			return GenerationResponse{}, lastErr
		case <-timer.C:
		}
	}
	return GenerationResponse{}, lastErr
}

func generateStreamWithOneRetry(ctx context.Context, client ModelClient, request GenerationRequest, onDelta func(string) error) (GenerationResponse, error) {
	streamingClient, ok := client.(StreamingModelClient)
	if !ok {
		response, err := generateWithOneRetry(ctx, client, request)
		if err == nil && onDelta != nil {
			err = onDelta(response.Content)
		}
		return response, err
	}
	emitted := false
	emit := func(delta string) error {
		emitted = true
		if onDelta == nil {
			return nil
		}
		return onDelta(delta)
	}
	var lastErr error
	for attempt := 0; attempt <= 2; attempt++ {
		response, err := streamingClient.GenerateStream(ctx, request, emit)
		if err == nil || emitted {
			return response, err
		}
		lastErr = err
		var providerErr *ProviderError
		if !errors.As(err, &providerErr) || !providerErr.Retryable() || attempt == 2 {
			return GenerationResponse{}, err
		}
		timer := time.NewTimer(500 * time.Millisecond)
		select {
		case <-ctx.Done():
			timer.Stop()
			return GenerationResponse{}, lastErr
		case <-timer.C:
		}
	}
	return GenerationResponse{}, lastErr
}
