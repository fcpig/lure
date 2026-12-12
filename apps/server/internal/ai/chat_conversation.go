package ai

import (
	"context"
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"time"

	"gorm.io/gorm"
	"lure.local/server/internal/audit"
	"lure.local/server/internal/model"
)

const (
	// generalChatHistoryLimit bounds replay to a few recent messages. The
	// prompt builder applies a second token budget before any model request.
	generalChatHistoryLimit = chatHistoryMessageLimit
	// Keep chat storage bounded for the single-file demo. The visible history
	// remains long enough for a normal teaching session, while stale chats no
	// longer make the packaged SQLite database grow forever.
	generalChatMessageLimit      = 30
	generalChatConversationLimit = 50
	generalChatStorageLimitBytes = 5 << 20
	generalChatTitleMax          = 40
)

const ConversationKindGeneral = "general"

type ChatMessageView struct {
	ID        string       `json:"id"`
	Role      string       `json:"role"`
	Content   string       `json:"content"`
	CreatedAt time.Time    `json:"createdAt"`
	Sources   []ChatSource `json:"sources,omitempty"`
}

type ChatConversationView struct {
	ID                  string            `json:"id"`
	Title               string            `json:"title"`
	Channel             string            `json:"channel"`
	Mode                string            `json:"mode,omitempty"`
	TrainingChallengeID *string           `json:"trainingChallengeId,omitempty"`
	ChallengeRevisionID *string           `json:"challengeRevisionId,omitempty"`
	Messages            []ChatMessageView `json:"messages"`
}

type ChatTurn struct {
	ConversationID   string          `json:"conversationId"`
	UserMessage      ChatMessageView `json:"userMessage"`
	AssistantMessage ChatMessageView `json:"assistantMessage"`
}

// ChatConversationSummary is one sidebar entry for a general subject Q&A
// conversation. Challenge conversations are intentionally not exposed.
type ChatConversationSummary struct {
	ID        string    `json:"id"`
	Kind      string    `json:"kind"`
	Title     string    `json:"title"`
	Channel   string    `json:"channel"`
	Mode      string    `json:"mode,omitempty"`
	UpdatedAt time.Time `json:"updatedAt"`
}

// ListConversations returns only general subject Q&A conversations. Historic
// challenge-conversation rows are deliberately unreachable after the AI
// data-boundary redesign.
func (service *Service) ListConversations(ctx context.Context, actor model.User) ([]ChatConversationSummary, error) {
	summaries := []ChatConversationSummary{}
	var general []model.ChatConversation
	if err := service.db.WithContext(ctx).Where("user_id = ?", actor.ID).
		Order("updated_at DESC, id DESC").Limit(generalChatConversationLimit).Find(&general).Error; err != nil {
		return nil, err
	}
	for _, conversation := range general {
		summaries = append(summaries, ChatConversationSummary{
			ID: conversation.ID, Kind: ConversationKindGeneral, Title: conversation.Title,
			Channel: conversation.Channel, Mode: conversation.Mode, UpdatedAt: conversation.UpdatedAt,
		})
	}
	sort.Slice(summaries, func(left, right int) bool {
		return summaries[left].UpdatedAt.After(summaries[right].UpdatedAt)
	})
	return summaries, nil
}

// GetConversation returns one general conversation with its messages.
func (service *Service) GetConversation(ctx context.Context, actor model.User, conversationID string) (ChatConversationView, error) {
	conversation, err := service.loadChatConversation(ctx, actor, conversationID)
	if err != nil {
		return ChatConversationView{}, err
	}
	return service.chatConversationView(ctx, conversation)
}

// DeleteConversation removes one general conversation and its messages.
func (service *Service) DeleteConversation(ctx context.Context, actor model.User, conversationID string) error {
	conversation, err := service.loadChatConversation(ctx, actor, conversationID)
	if err != nil {
		return err
	}
	return service.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Where("conversation_id = ?", conversation.ID).
			Delete(&model.ChatConversationMessage{}).Error; err != nil {
			return err
		}
		if err := tx.Delete(&conversation).Error; err != nil {
			return err
		}
		return audit.Record(ctx, tx, &actor.ID, "ai.chat_clear", "chat_conversation", conversation.ID, "")
	})
}

func (service *Service) loadChatConversation(ctx context.Context, actor model.User, conversationID string) (model.ChatConversation, error) {
	var conversation model.ChatConversation
	err := service.db.WithContext(ctx).First(&conversation, "id = ?", conversationID).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return model.ChatConversation{}, ErrNotFound
	}
	if err != nil {
		return model.ChatConversation{}, err
	}
	if conversation.UserID != actor.ID {
		return model.ChatConversation{}, ErrForbidden
	}
	return conversation, nil
}

func (service *Service) chatConversationView(ctx context.Context, conversation model.ChatConversation) (ChatConversationView, error) {
	view := ChatConversationView{
		ID: conversation.ID, Title: conversation.Title, Channel: conversation.Channel, Mode: conversation.Mode,
		TrainingChallengeID: conversation.TrainingChallengeID, ChallengeRevisionID: conversation.ChallengeRevisionID, Messages: []ChatMessageView{},
	}
	messages, err := service.loadChatMessages(ctx, conversation.ID, generalChatMessageLimit)
	if err != nil {
		return ChatConversationView{}, err
	}
	for _, message := range messages {
		view.Messages = append(view.Messages, chatMessageView(message))
	}
	return view, nil
}

// trimChatStorage removes only the oldest completed chat data for one user.
// It is invoked after a response has been committed; a transient cleanup
// failure must never turn a successful model reply into an API failure.
func (service *Service) trimChatStorage(ctx context.Context, userID, conversationID string) error {
	return service.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var staleMessages []model.ChatConversationMessage
		if err := tx.Where("conversation_id = ?", conversationID).
			Order("created_at DESC, id DESC").Offset(generalChatMessageLimit).Find(&staleMessages).Error; err != nil {
			return err
		}
		if len(staleMessages) > 0 {
			if err := tx.Delete(&staleMessages).Error; err != nil {
				return err
			}
		}

		var staleConversations []model.ChatConversation
		if err := tx.Where("user_id = ?", userID).
			Order("updated_at DESC, id DESC").Offset(generalChatConversationLimit).Find(&staleConversations).Error; err != nil {
			return err
		}
		for _, stale := range staleConversations {
			if err := tx.Where("conversation_id = ?", stale.ID).Delete(&model.ChatConversationMessage{}).Error; err != nil {
				return err
			}
			if err := tx.Delete(&stale).Error; err != nil {
				return err
			}
		}

		var totalBytes int64
		if err := tx.Raw(`SELECT COALESCE(SUM(length(CAST(messages.content AS BLOB)) + length(CAST(messages.sources AS BLOB))), 0)
			FROM chat_conversation_messages AS messages
			JOIN chat_conversations AS conversations ON conversations.id = messages.conversation_id
			WHERE conversations.user_id = ?`, userID).Scan(&totalBytes).Error; err != nil {
			return err
		}
		if totalBytes <= generalChatStorageLimitBytes {
			return nil
		}
		var retained []model.ChatConversation
		if err := tx.Where("user_id = ?", userID).Order("updated_at DESC, id DESC").Find(&retained).Error; err != nil {
			return err
		}
		for index := len(retained) - 1; index >= 0 && totalBytes > generalChatStorageLimitBytes; index-- {
			stale := retained[index]
			var conversationBytes int64
			if err := tx.Raw(`SELECT COALESCE(SUM(length(CAST(content AS BLOB)) + length(CAST(sources AS BLOB))), 0)
				FROM chat_conversation_messages WHERE conversation_id = ?`, stale.ID).Scan(&conversationBytes).Error; err != nil {
				return err
			}
			if err := tx.Where("conversation_id = ?", stale.ID).Delete(&model.ChatConversationMessage{}).Error; err != nil {
				return err
			}
			if err := tx.Delete(&stale).Error; err != nil {
				return err
			}
			totalBytes -= conversationBytes
		}
		return nil
	})
}

func (service *Service) loadChatMessages(ctx context.Context, conversationID string, limit int) ([]model.ChatConversationMessage, error) {
	var descending []model.ChatConversationMessage
	if err := service.db.WithContext(ctx).Where("conversation_id = ?", conversationID).
		Order("created_at DESC, id DESC").Limit(limit).Find(&descending).Error; err != nil {
		return nil, err
	}
	messages := make([]model.ChatConversationMessage, len(descending))
	for index := range descending {
		messages[len(descending)-1-index] = descending[index]
	}
	return messages, nil
}

func chatTitleFromMessage(message string) string {
	title := strings.TrimSpace(strings.ReplaceAll(message, "\n", " "))
	if runes := []rune(title); len(runes) > generalChatTitleMax {
		return string(runes[:generalChatTitleMax])
	}
	if title == "" {
		return "新对话"
	}
	return title
}

func chatMessageView(message model.ChatConversationMessage) ChatMessageView {
	view := ChatMessageView{ID: message.ID, Role: message.Role, Content: message.Content, CreatedAt: message.CreatedAt}
	_ = json.Unmarshal([]byte(message.Sources), &view.Sources)
	return view
}
