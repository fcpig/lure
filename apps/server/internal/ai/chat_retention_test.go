package ai

import (
	"context"
	"fmt"
	"testing"
	"time"

	"lure.local/server/internal/database"
	"lure.local/server/internal/model"
)

func TestTrimChatStorageKeepsRecentBoundedHistory(t *testing.T) {
	store := database.NewTestStore(t)
	user := database.MustCreateUser(t, store.ORM, "retention_student", model.RoleStudent)
	service := NewService(store.ORM, func(context.Context) (Settings, error) { return Settings{}, nil })

	base := time.Now().UTC()
	conversations := make([]model.ChatConversation, 0, generalChatConversationLimit+1)
	for index := 0; index <= generalChatConversationLimit; index++ {
		conversation := model.ChatConversation{
			UserID: user.ID, Channel: model.ChatChannelWeb, Title: fmt.Sprintf("conversation-%d", index),
		}
		if err := store.ORM.Create(&conversation).Error; err != nil {
			t.Fatalf("create conversation %d: %v", index, err)
		}
		if err := store.ORM.Model(&conversation).Update("updated_at", base.Add(-time.Duration(index)*time.Minute)).Error; err != nil {
			t.Fatalf("set conversation timestamp %d: %v", index, err)
		}
		conversations = append(conversations, conversation)
	}
	current := conversations[0]
	for index := 0; index < generalChatMessageLimit+2; index++ {
		message := model.ChatConversationMessage{ConversationID: current.ID, Role: model.ChatMessageUser, Content: fmt.Sprintf("message-%d", index)}
		if err := store.ORM.Create(&message).Error; err != nil {
			t.Fatalf("create message %d: %v", index, err)
		}
		if err := store.ORM.Model(&message).Update("created_at", base.Add(-time.Duration(index)*time.Second)).Error; err != nil {
			t.Fatalf("set message timestamp %d: %v", index, err)
		}
	}

	if err := service.trimChatStorage(context.Background(), user.ID, current.ID); err != nil {
		t.Fatalf("trim chat storage: %v", err)
	}
	var conversationCount, messageCount int64
	if err := store.ORM.Model(&model.ChatConversation{}).Where("user_id = ?", user.ID).Count(&conversationCount).Error; err != nil {
		t.Fatalf("count conversations: %v", err)
	}
	if err := store.ORM.Model(&model.ChatConversationMessage{}).Where("conversation_id = ?", current.ID).Count(&messageCount).Error; err != nil {
		t.Fatalf("count messages: %v", err)
	}
	if conversationCount != generalChatConversationLimit {
		t.Fatalf("conversations = %d, want %d", conversationCount, generalChatConversationLimit)
	}
	if messageCount != generalChatMessageLimit {
		t.Fatalf("messages = %d, want %d", messageCount, generalChatMessageLimit)
	}
}
