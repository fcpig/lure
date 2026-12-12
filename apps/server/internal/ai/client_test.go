package ai_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"lure.local/server/internal/ai"
)

func openAIReply(model, content string) map[string]any {
	return map[string]any{
		"model":   model,
		"choices": []any{map[string]any{"message": map[string]any{"role": "assistant", "content": content}}},
	}
}

func TestAPIClientCallsConfiguredModelEndpoint(t *testing.T) {
	var received struct {
		Model     string `json:"model"`
		Stream    bool   `json:"stream"`
		MaxTokens int    `json:"max_tokens"`
		Messages  []struct {
			Role    string          `json:"role"`
			Content json.RawMessage `json:"content"`
		} `json:"messages"`
	}
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.Method != http.MethodPost {
			t.Fatalf("method = %s, want POST", request.Method)
		}
		if authorization := request.Header.Get("Authorization"); authorization != "Bearer local-secret" {
			t.Fatalf("authorization = %q", authorization)
		}
		if err := json.NewDecoder(request.Body).Decode(&received); err != nil {
			t.Fatalf("decode request: %v", err)
		}
		writer.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(writer).Encode(openAIReply("lure-model-v3", validReviewOutput))
	}))
	defer server.Close()

	client, err := ai.APIClientFactory(context.Background(), ai.Settings{APIBaseURL: server.URL, APIKey: "local-secret"})
	if err != nil {
		t.Fatalf("create client: %v", err)
	}
	response, err := client.Generate(context.Background(), ai.GenerationRequest{
		Task: "training_review", Model: "lure-ft", SystemPrompt: "system", Prompt: "evidence", MaxTokens: 2048,
	})
	if err != nil {
		t.Fatalf("generate: %v", err)
	}
	if received.Model != "lure-ft" || received.Stream || received.MaxTokens != 2048 {
		t.Fatalf("unexpected request envelope: %+v", received)
	}
	if len(received.Messages) != 2 ||
		received.Messages[0].Role != "system" || string(received.Messages[0].Content) != `"system"` ||
		received.Messages[1].Role != "user" || string(received.Messages[1].Content) != `"evidence"` {
		t.Fatalf("unexpected messages: %+v", received.Messages)
	}
	if response.Content != validReviewOutput || response.ModelVersion != "lure-model-v3" {
		t.Fatalf("unexpected response: %+v", response)
	}
}

func TestAPIClientStreamsOpenAICompatibleDeltas(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		var payload struct {
			Stream    bool `json:"stream"`
			MaxTokens int  `json:"max_tokens"`
		}
		if err := json.NewDecoder(request.Body).Decode(&payload); err != nil {
			t.Fatalf("decode request: %v", err)
		}
		if !payload.Stream || payload.MaxTokens != 1024 || request.Header.Get("Accept") != "text/event-stream" {
			t.Fatalf("stream request was not negotiated: stream=%v maxTokens=%d accept=%q", payload.Stream, payload.MaxTokens, request.Header.Get("Accept"))
		}
		writer.Header().Set("Content-Type", "text/event-stream")
		_, _ = fmt.Fprint(writer, "data: {\"model\":\"stream-model\",\"choices\":[{\"delta\":{\"content\":\"参数化\"}}]}\n\n")
		_, _ = fmt.Fprint(writer, "data: {\"choices\":[{\"delta\":{\"content\":\"查询\"}}]}\n\n")
		_, _ = fmt.Fprint(writer, "data: [DONE]\n\n")
	}))
	defer server.Close()

	client, err := ai.APIClientFactory(context.Background(), ai.Settings{APIBaseURL: server.URL})
	if err != nil {
		t.Fatalf("create client: %v", err)
	}
	streamingClient, ok := client.(ai.StreamingModelClient)
	if !ok {
		t.Fatal("API client does not implement streaming")
	}
	var deltas []string
	response, err := streamingClient.GenerateStream(context.Background(), ai.GenerationRequest{
		Model: "stream-model", SystemPrompt: "system", Prompt: "prompt", MaxTokens: 1024,
	}, func(delta string) error {
		deltas = append(deltas, delta)
		return nil
	})
	if err != nil {
		t.Fatalf("stream: %v", err)
	}
	if strings.Join(deltas, "") != "参数化查询" || response.Content != "参数化查询" || response.ModelVersion != "stream-model" {
		t.Fatalf("unexpected stream: deltas=%q response=%+v", deltas, response)
	}
}

func TestAPIClientRejectsInterruptedStream(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
		writer.Header().Set("Content-Type", "text/event-stream")
		_, _ = fmt.Fprint(writer, "data: {\"choices\":[{\"delta\":{\"content\":\"未完成\"}}]}\n\n")
	}))
	defer server.Close()
	client, err := ai.APIClientFactory(context.Background(), ai.Settings{APIBaseURL: server.URL})
	if err != nil {
		t.Fatal(err)
	}
	streamingClient := client.(ai.StreamingModelClient)
	if _, err := streamingClient.GenerateStream(context.Background(), ai.GenerationRequest{SystemPrompt: "s", Prompt: "p"}, nil); err == nil {
		t.Fatal("expected an interrupted stream to fail")
	}
}

func TestAPIClientSendsImagesAsImageURLParts(t *testing.T) {
	var userContent json.RawMessage
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		var payload struct {
			Messages []struct {
				Role    string          `json:"role"`
				Content json.RawMessage `json:"content"`
			} `json:"messages"`
		}
		if err := json.NewDecoder(request.Body).Decode(&payload); err != nil {
			t.Fatalf("decode request: %v", err)
		}
		userContent = payload.Messages[1].Content
		_ = json.NewEncoder(writer).Encode(openAIReply("vision-model", "图里是 500 报错。"))
	}))
	defer server.Close()

	client, err := ai.APIClientFactory(context.Background(), ai.Settings{APIBaseURL: server.URL})
	if err != nil {
		t.Fatalf("create client: %v", err)
	}
	image := "data:image/png;base64,iVBORw0KGgo="
	if _, err := client.Generate(context.Background(), ai.GenerationRequest{
		SystemPrompt: "system", Prompt: "看图", Images: []string{image},
	}); err != nil {
		t.Fatalf("generate: %v", err)
	}
	var parts []struct {
		Type     string `json:"type"`
		Text     string `json:"text"`
		ImageURL *struct {
			URL string `json:"url"`
		} `json:"image_url"`
	}
	if err := json.Unmarshal(userContent, &parts); err != nil {
		t.Fatalf("user content is not a parts array: %v (%s)", err, userContent)
	}
	if len(parts) != 2 || parts[0].Type != "text" || parts[0].Text != "看图" ||
		parts[1].Type != "image_url" || parts[1].ImageURL == nil || parts[1].ImageURL.URL != image {
		t.Fatalf("unexpected parts: %+v", parts)
	}
}

func TestAPIClientOmitsOptionalSamplingParameters(t *testing.T) {
	var payload map[string]json.RawMessage
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if err := json.NewDecoder(request.Body).Decode(&payload); err != nil {
			t.Fatalf("decode request: %v", err)
		}
		_ = json.NewEncoder(writer).Encode(openAIReply("lure-model", "ok"))
	}))
	defer server.Close()

	client, err := ai.APIClientFactory(context.Background(), ai.Settings{APIBaseURL: server.URL})
	if err != nil {
		t.Fatalf("create client: %v", err)
	}
	if _, err := client.Generate(context.Background(), ai.GenerationRequest{Model: "strict-model", SystemPrompt: "system", Prompt: "hello"}); err != nil {
		t.Fatalf("generate: %v", err)
	}
	if _, found := payload["temperature"]; found {
		t.Fatalf("temperature must be omitted for strict OpenAI-compatible models: %s", payload["temperature"])
	}
}

func TestAPIClientRejectsOversizedTextAndMultipleImagesBeforeNetwork(t *testing.T) {
	calls := 0
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		calls++
		_ = json.NewEncoder(writer).Encode(openAIReply("model", "unexpected"))
	}))
	defer server.Close()
	client, err := ai.APIClientFactory(context.Background(), ai.Settings{APIBaseURL: server.URL})
	if err != nil {
		t.Fatal(err)
	}
	for name, request := range map[string]ai.GenerationRequest{
		"text":   {SystemPrompt: strings.Repeat("字", 16_001)},
		"images": {SystemPrompt: "s", Prompt: "p", Images: []string{"one", "two"}},
	} {
		if _, err := client.Generate(context.Background(), request); err == nil {
			t.Fatalf("%s: expected request rejection", name)
		} else if ai.ProviderFailureKindOf(err) != ai.ProviderFailureRequest {
			t.Fatalf("%s: unexpected failure kind %s", name, ai.ProviderFailureKindOf(err))
		}
	}
	if calls != 0 {
		t.Fatalf("invalid requests reached provider: %d", calls)
	}
}

func TestAPIClientRejectsMissingEndpointAndUpstreamFailure(t *testing.T) {
	if _, err := ai.APIClientFactory(context.Background(), ai.Settings{}); err == nil {
		t.Fatal("expected missing endpoint error")
	}
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
		writer.WriteHeader(http.StatusBadGateway)
		_, _ = writer.Write([]byte("internal details must not be reflected"))
	}))
	defer server.Close()
	client, err := ai.APIClientFactory(context.Background(), ai.Settings{APIBaseURL: server.URL})
	if err != nil {
		t.Fatalf("create client: %v", err)
	}
	if _, err := client.Generate(context.Background(), ai.GenerationRequest{}); err == nil {
		t.Fatal("expected upstream status error")
	} else {
		var providerErr *ai.ProviderError
		if !errors.As(err, &providerErr) || providerErr.Kind != ai.ProviderFailureUpstream || providerErr.StatusCode != http.StatusBadGateway {
			t.Fatalf("unexpected provider error: %#v", err)
		}
	}

	emptyServer := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(writer).Encode(map[string]any{"model": "m", "choices": []any{}})
	}))
	defer emptyServer.Close()
	emptyClient, err := ai.APIClientFactory(context.Background(), ai.Settings{APIBaseURL: emptyServer.URL})
	if err != nil {
		t.Fatalf("create client: %v", err)
	}
	if _, err := emptyClient.Generate(context.Background(), ai.GenerationRequest{}); err == nil {
		t.Fatal("expected no-choices error")
	}

	errorServer := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(writer).Encode(map[string]any{"error": map[string]any{"message": "bad image"}})
	}))
	defer errorServer.Close()
	errorClient, err := ai.APIClientFactory(context.Background(), ai.Settings{APIBaseURL: errorServer.URL})
	if err != nil {
		t.Fatalf("create client: %v", err)
	}
	if _, err := errorClient.Generate(context.Background(), ai.GenerationRequest{}); err == nil {
		t.Fatal("expected upstream error message")
	}
}
