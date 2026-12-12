package database

import (
	"golang.org/x/crypto/bcrypt"
	"lure.local/server/internal/auth"
	"lure.local/server/internal/model"
	"testing"
	"time"
)

const TestAccountPassword = legacyDemoPassword

func TestAdminBootstrapAndLegacyRotation(t *testing.T) {
	s := NewTestStore(t)
	for _, p := range []string{"", TestAccountPassword, "                "} {
		if s.EnsureAdministrator(p) == nil {
			t.Fatal("accepted missing or weak password")
		}
	}
	hash, err := auth.HashPassword(TestAccountPassword)
	if err != nil {
		t.Fatal(err)
	}
	u := model.User{Username: "lure", Email: "lure@admin.local", Role: model.RoleAdmin, PasswordHash: hash}
	if err := s.ORM.Create(&u).Error; err != nil {
		t.Fatal(err)
	}
	if err := s.ORM.Create(&model.Session{UserID: u.ID, TokenHash: "old", ExpiresAt: time.Now().Add(time.Hour)}).Error; err != nil {
		t.Fatal(err)
	}
	if s.EnsureAdministrator("") == nil {
		t.Fatal("accepted legacy admin without replacement")
	}
	const next = "test-only-replacement"
	for _, p := range []string{next, "another-test-password", ""} {
		if err := s.EnsureAdministrator(p); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.ORM.First(&u, "id = ?", u.ID).Error; err != nil {
		t.Fatal(err)
	}
	if bcrypt.CompareHashAndPassword([]byte(u.PasswordHash), []byte(next)) != nil {
		t.Fatal("incorrect password after restart")
	}
	var n int64
	if err := s.ORM.Model(&model.Session{}).Where("user_id = ?", u.ID).Count(&n).Error; err != nil || n != 0 {
		t.Fatal("old session retained", err)
	}
}
