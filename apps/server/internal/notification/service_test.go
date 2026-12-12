package notification

import (
	"context"
	"fmt"
	"testing"

	"github.com/libtnb/sqlite"
	"gorm.io/gorm"
	"lure.local/server/internal/model"
)

func newNotificationTestService(t *testing.T) (*Service, *gorm.DB, model.User) {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(fmt.Sprintf("file:%s?mode=memory&cache=shared", t.Name())), &gorm.Config{})
	if err != nil {
		t.Fatalf("open test database: %v", err)
	}
	if err := db.AutoMigrate(
		&model.User{}, &model.Class{}, &model.ClassMembership{}, &model.AuditLog{},
		&model.SystemNotification{}, &model.SystemNotificationRecipient{},
	); err != nil {
		t.Fatalf("migrate test database: %v", err)
	}
	teacher := model.User{Username: "teacher", Email: "teacher@test.local", Role: model.RoleTeacher}
	if err := db.Create(&teacher).Error; err != nil {
		t.Fatalf("create teacher: %v", err)
	}
	return NewService(db), db, teacher
}

func TestSendExpandsAllAndClassRecipients(t *testing.T) {
	service, db, teacher := newNotificationTestService(t)
	ctx := context.Background()
	students := []model.User{
		{Username: "student01", Email: "student01@test.local", Role: model.RoleStudent},
		{Username: "student02", Email: "student02@test.local", Role: model.RoleStudent},
	}
	for index := range students {
		if err := db.Create(&students[index]).Error; err != nil {
			t.Fatalf("create student: %v", err)
		}
	}
	class := model.Class{Name: "通知测试班", OwnerID: teacher.ID}
	if err := db.Create(&class).Error; err != nil {
		t.Fatalf("create class: %v", err)
	}
	if err := db.Create(&model.ClassMembership{ClassID: class.ID, UserID: students[0].ID, Role: model.RoleStudent}).Error; err != nil {
		t.Fatalf("create membership: %v", err)
	}

	allView, err := service.Send(ctx, teacher, SendInput{Content: "全体提醒", TargetType: model.NotificationTargetAll})
	if err != nil || allView.RecipientCount != 2 {
		t.Fatalf("send all = %#v, err = %v", allView, err)
	}
	classView, err := service.Send(ctx, teacher, SendInput{Content: "班级提醒", TargetType: model.NotificationTargetClass, TargetID: class.ID})
	if err != nil || classView.RecipientCount != 1 {
		t.Fatalf("send class = %#v, err = %v", classView, err)
	}

	var recipientCount int64
	if err := db.Model(&model.SystemNotificationRecipient{}).Count(&recipientCount).Error; err != nil {
		t.Fatalf("count recipients: %v", err)
	}
	if recipientCount != 3 {
		t.Fatalf("recipient rows = %d, want 3", recipientCount)
	}
}

func TestSendRejectsUnsupportedOrArchivedTargets(t *testing.T) {
	service, db, teacher := newNotificationTestService(t)
	ctx := context.Background()
	student := model.User{Username: "student", Email: "student@test.local", Role: model.RoleStudent}
	if err := db.Create(&student).Error; err != nil {
		t.Fatalf("create student: %v", err)
	}
	class := model.Class{Name: "归档班级", OwnerID: teacher.ID, Archived: true}
	if err := db.Create(&class).Error; err != nil {
		t.Fatalf("create archived class: %v", err)
	}

	if _, err := service.Send(ctx, teacher, SendInput{Content: "不支持", TargetType: model.NotificationTargetStudent, TargetID: student.ID}); err != ErrInvalidInput {
		t.Fatalf("student target error = %v, want %v", err, ErrInvalidInput)
	}
	if _, err := service.Send(ctx, teacher, SendInput{Content: "不应发送", TargetType: model.NotificationTargetClass, TargetID: class.ID}); err != ErrArchived {
		t.Fatalf("archived target error = %v, want %v", err, ErrArchived)
	}
}
