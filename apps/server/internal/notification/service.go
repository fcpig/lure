package notification

import (
	"context"
	"errors"
	"strings"
	"time"

	"gorm.io/gorm"
	"lure.local/server/internal/audit"
	"lure.local/server/internal/model"
)

var (
	ErrForbidden    = errors.New("notification forbidden")
	ErrInvalidInput = errors.New("notification input invalid")
	ErrNotFound     = errors.New("notification target not found")
	ErrNoRecipients = errors.New("notification has no recipients")
	ErrArchived     = errors.New("notification target archived")
)

type Service struct{ db *gorm.DB }

func NewService(db *gorm.DB) *Service { return &Service{db: db} }

type SendInput struct {
	Title      string `json:"title"`
	Content    string `json:"content"`
	TargetType string `json:"targetType"`
	TargetID   string `json:"targetId"`
}

type SentView struct {
	ID             string    `json:"id"`
	Title          string    `json:"title"`
	Content        string    `json:"content"`
	TargetType     string    `json:"targetType"`
	TargetID       string    `json:"targetId,omitempty"`
	TargetName     string    `json:"targetName"`
	RecipientCount int       `json:"recipientCount"`
	ReadCount      int       `json:"readCount"`
	CreatedAt      time.Time `json:"createdAt"`
}

type ReceivedView struct {
	ID         string     `json:"id"`
	Title      string     `json:"title"`
	Content    string     `json:"content"`
	SenderName string     `json:"senderName"`
	ReadAt     *time.Time `json:"readAt,omitempty"`
	CreatedAt  time.Time  `json:"createdAt"`
}

func (service *Service) Send(ctx context.Context, actor model.User, input SendInput) (SentView, error) {
	input.Title = strings.TrimSpace(input.Title)
	input.Content = strings.TrimSpace(input.Content)
	input.TargetType = strings.TrimSpace(input.TargetType)
	input.TargetID = strings.TrimSpace(input.TargetID)
	if actor.Role != model.RoleTeacher {
		return SentView{}, ErrForbidden
	}
	if len([]rune(input.Title)) > 80 || input.Content == "" || len([]rune(input.Content)) > 1000 {
		return SentView{}, ErrInvalidInput
	}
	if input.Title == "" {
		input.Title = "教学通知"
	}

	var recipients []model.User
	targetName := "全部学生"
	query := service.db.WithContext(ctx).Where("users.role = ? AND users.disabled = ?", model.RoleStudent, false)
	switch input.TargetType {
	case model.NotificationTargetAll:
		input.TargetID = ""
	case model.NotificationTargetClass:
		var class model.Class
		if err := service.db.WithContext(ctx).First(&class, "id = ?", input.TargetID).Error; err != nil {
			return SentView{}, mapNotFound(err)
		}
		if class.OwnerID != actor.ID {
			return SentView{}, ErrForbidden
		}
		if class.Archived {
			return SentView{}, ErrArchived
		}
		targetName = class.Name
		query = query.Joins("JOIN class_memberships ON class_memberships.user_id = users.id").
			Where("class_memberships.class_id = ?", class.ID)
	default:
		return SentView{}, ErrInvalidInput
	}
	if err := query.Order("users.username").Find(&recipients).Error; err != nil {
		return SentView{}, err
	}
	if len(recipients) == 0 {
		return SentView{}, ErrNoRecipients
	}
	notice := model.SystemNotification{
		SenderID: actor.ID, Title: input.Title, Content: input.Content,
		TargetType: input.TargetType, TargetID: input.TargetID, TargetName: targetName,
	}
	err := service.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Create(&notice).Error; err != nil {
			return err
		}
		rows := make([]model.SystemNotificationRecipient, 0, len(recipients))
		for _, student := range recipients {
			rows = append(rows, model.SystemNotificationRecipient{NotificationID: notice.ID, StudentID: student.ID})
		}
		if err := tx.Create(&rows).Error; err != nil {
			return err
		}
		return audit.Record(ctx, tx, &actor.ID, "notification.send", "system_notification", notice.ID, targetName)
	})
	if err != nil {
		return SentView{}, err
	}
	return SentView{ID: notice.ID, Title: notice.Title, Content: notice.Content, TargetType: notice.TargetType,
		TargetID: notice.TargetID, TargetName: notice.TargetName, RecipientCount: len(recipients), CreatedAt: notice.CreatedAt}, nil
}

func (service *Service) List(ctx context.Context, actor model.User) (any, error) {
	switch actor.Role {
	case model.RoleTeacher:
		items := []SentView{}
		err := service.db.WithContext(ctx).Table("system_notifications AS notices").
			Select(`notices.id, notices.title, notices.content, notices.target_type, notices.target_id,
				notices.target_name, notices.created_at, COUNT(recipients.id) AS recipient_count,
				SUM(CASE WHEN recipients.read_at IS NOT NULL THEN 1 ELSE 0 END) AS read_count`).
			Joins("LEFT JOIN system_notification_recipients AS recipients ON recipients.notification_id = notices.id").
			Where("notices.sender_id = ?", actor.ID).
			Group("notices.id").Order("notices.created_at DESC").Limit(50).Scan(&items).Error
		return map[string]any{"items": items}, err
	case model.RoleStudent:
		items := []ReceivedView{}
		err := service.db.WithContext(ctx).Table("system_notification_recipients AS recipients").
			Select(`notices.id, notices.title, notices.content, senders.username AS sender_name,
				recipients.read_at, notices.created_at`).
			Joins("JOIN system_notifications AS notices ON notices.id = recipients.notification_id").
			Joins("JOIN users AS senders ON senders.id = notices.sender_id").
			Where("recipients.student_id = ?", actor.ID).
			Order("notices.created_at DESC").Limit(50).Scan(&items).Error
		return map[string]any{"items": items}, err
	default:
		return nil, ErrForbidden
	}
}

func (service *Service) MarkRead(ctx context.Context, actor model.User, notificationID string) error {
	if actor.Role != model.RoleStudent {
		return ErrForbidden
	}
	now := time.Now().UTC()
	result := service.db.WithContext(ctx).Model(&model.SystemNotificationRecipient{}).
		Where("notification_id = ? AND student_id = ?", notificationID, actor.ID).
		Update("read_at", now)
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected == 0 {
		return ErrNotFound
	}
	return nil
}

func (service *Service) Delete(ctx context.Context, actor model.User, notificationID string) error {
	if actor.Role != model.RoleTeacher {
		return ErrForbidden
	}
	return service.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var notice model.SystemNotification
		if err := tx.First(&notice, "id = ?", notificationID).Error; err != nil {
			return mapNotFound(err)
		}
		if notice.SenderID != actor.ID {
			return ErrForbidden
		}
		if err := tx.Delete(&notice).Error; err != nil {
			return err
		}
		return audit.Record(ctx, tx, &actor.ID, "notification.delete", "system_notification", notice.ID, "")
	})
}

func mapNotFound(err error) error {
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return ErrNotFound
	}
	return err
}
