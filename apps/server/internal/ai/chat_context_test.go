package ai

import (
	"encoding/json"
	"strings"
	"testing"

	"lure.local/server/internal/model"
)

func TestBuildChatPromptSourcesMatchBudgetedExcerpts(t *testing.T) {
	knowledge := []chatKnowledgeChunk{
		{ChatSource: ChatSource{Name: "教材一", Chapter: "第一章"}, Excerpt: strings.Repeat("甲", 900)},
		{ChatSource: ChatSource{Name: "教材二", Chapter: "第二章"}, Excerpt: strings.Repeat("乙", 900)},
	}
	fullPrompt, fullSources, err := buildChatPrompt(nil, "问题", "", "", nil, nil, chatPromptTokenBudget, knowledge)
	if err != nil || len(fullSources) != 2 {
		t.Fatalf("build full prompt: sources=%#v err=%v", fullSources, err)
	}
	// A budget just below the full prompt must discard its final source.
	prompt, sources, err := buildChatPrompt(nil, "问题", "", "", nil, nil, estimatedTokenCount(fullPrompt)-1, knowledge)
	if err != nil || len(sources) != 1 {
		t.Fatalf("build constrained prompt: sources=%#v err=%v", sources, err)
	}
	var payload chatPromptPayload
	if err := json.Unmarshal([]byte(prompt[strings.Index(prompt, "{"):]), &payload); err != nil {
		t.Fatal(err)
	}
	if len(payload.Knowledge) != len(sources) || sources[0].Excerpt != payload.Knowledge[0].Excerpt || len([]rune(sources[0].Excerpt)) != 250 {
		t.Fatalf("saved sources differ from actual model excerpts: %#v", sources)
	}
}

func TestBuildChatPromptBoundsHistoricalAndChallengeContext(t *testing.T) {
	history := []model.ChatConversationMessage{{
		Role:    model.ChatMessageUser,
		Content: "history-" + strings.Repeat("x", chatHistoryMessageTokenLimit) + "-history-tail",
	}}
	challenge := &desktopChallengeContext{
		Description: strings.Repeat("d", desktopDescriptionTokenLimit) + "-description-tail",
	}
	prompt, _, err := buildChatPrompt(history, "当前问题", "", "", nil, challenge, maxModelInputRunes, nil)
	if err != nil {
		t.Fatalf("build prompt: %v", err)
	}
	if strings.Contains(prompt, "history-tail") {
		t.Fatalf("oversized history was not clipped: %s", prompt)
	}
	if !strings.Contains(prompt, "…") || !strings.Contains(prompt, "description-tail") {
		t.Fatalf("trimmed challenge did not retain its ending: %s", prompt)
	}
	if got := estimatedTokenCount(prompt); got > maxModelInputRunes {
		t.Fatalf("prompt has %d estimated tokens, want at most %d", got, maxModelInputRunes)
	}
}

func TestBuildChatPromptKeepsOnlyRecentHistoryWithinTokenBudget(t *testing.T) {
	history := make([]model.ChatConversationMessage, 0, 8)
	for index := 0; index < 8; index++ {
		history = append(history, model.ChatConversationMessage{Role: model.ChatMessageUser, Content: string(rune('0'+index)) + strings.Repeat("旧", 300)})
	}
	knowledge := []chatKnowledgeChunk{
		{Excerpt: strings.Repeat("知", 900)}, {Excerpt: strings.Repeat("识", 900)}, {Excerpt: strings.Repeat("库", 900)},
	}
	prompt, _, err := buildChatPrompt(history, "当前问题", "", "", nil, nil, chatPromptTokenBudget, knowledge)
	if err != nil {
		t.Fatalf("build prompt: %v", err)
	}
	if strings.Contains(prompt, string(rune('0'))) || strings.Contains(prompt, string(rune('1'))) {
		t.Fatalf("old history leaked into prompt: %s", prompt)
	}
	for _, suffix := range []string{"2", "3", "4", "5", "6", "7"} {
		if !strings.Contains(prompt, suffix) {
			t.Fatalf("recent history %q missing from prompt: %s", suffix, prompt)
		}
	}
	if got := estimatedTokenCount(prompt); got > chatPromptTokenBudget {
		t.Fatalf("prompt has %d estimated tokens, want at most %d", got, chatPromptTokenBudget)
	}
}

func TestBuildChatPromptClipsLargeReferenceFileWithinTokenBudget(t *testing.T) {
	fileText := "file-start-" + strings.Repeat("文", chatMaxFileTextRunes) + "-file-end"
	prompt, _, err := buildChatPrompt(nil, "当前问题", "note.txt", fileText, nil, nil, chatPromptTokenBudget, nil)
	if err != nil {
		t.Fatalf("large valid reference file should be clipped: %v", err)
	}
	if !strings.Contains(prompt, "file-start-") || !strings.Contains(prompt, "-file-end") {
		t.Fatalf("clipped reference file did not retain both boundaries: %s", prompt)
	}
	if got := estimatedTokenCount(prompt); got > chatPromptTokenBudget {
		t.Fatalf("prompt has %d estimated tokens, want at most %d", got, chatPromptTokenBudget)
	}
}

func TestValidateGenerationRequestReservesCompletionTokens(t *testing.T) {
	err := validateGenerationRequest(GenerationRequest{
		SystemPrompt: strings.Repeat("中", 8_000),
		MaxTokens:    chatMaxTokens,
	})
	if err == nil || !strings.Contains(err.Error(), "token context budget") {
		t.Fatalf("want token budget rejection, got %v", err)
	}
}
