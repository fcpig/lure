package auth

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/libtnb/sqlite"
	"gorm.io/gorm"
	"lure.local/server/internal/model"
)

func newTestService(t *testing.T, user model.User) *Service {
	t.Helper()
	dsn := fmt.Sprintf("file:%s?mode=memory&cache=shared", t.Name())
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{})
	if err != nil {
		t.Fatalf("open database: %v", err)
	}
	if err := db.AutoMigrate(&model.User{}, &model.Session{}, &model.AuditLog{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	hash, err := HashPassword("lure123456")
	if err != nil {
		t.Fatalf("hash password: %v", err)
	}
	user.PasswordHash = hash
	if err := db.Create(&user).Error; err != nil {
		t.Fatalf("create user: %v", err)
	}
	return NewService(db, time.Hour)
}

func TestExpiredSessionIsRejected(t *testing.T) {
	service := newTestService(t, model.User{
		Username: "student", Email: "student@lure.local", Role: model.RoleStudent,
	})
	now := time.Date(2026, 7, 13, 12, 0, 0, 0, time.UTC)
	service.now = func() time.Time { return now }
	_, token, err := service.Login(context.Background(), "test-client", "student", "lure123456")
	if err != nil {
		t.Fatalf("login: %v", err)
	}
	now = now.Add(2 * time.Hour)
	if _, err := service.CurrentUser(context.Background(), token); !errors.Is(err, ErrUnauthenticated) {
		t.Fatalf("current user error = %v, want unauthenticated", err)
	}
}

func TestDisabledUserCannotLogin(t *testing.T) {
	service := newTestService(t, model.User{
		Username: "disabled", Email: "disabled@lure.local", Role: model.RoleStudent, Disabled: true,
	})
	if _, _, err := service.Login(context.Background(), "test-client", "disabled", "lure123456"); !errors.Is(err, ErrDisabled) {
		t.Fatalf("login error = %v, want disabled", err)
	}
}
