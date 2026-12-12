package database

import (
	"errors"
	"strings"

	"golang.org/x/crypto/bcrypt"
	"gorm.io/gorm"
	"lure.local/server/internal/auth"
	"lure.local/server/internal/model"
)

func installAdminSchema(db *gorm.DB) error {
	if err := db.AutoMigrate(&model.AIModelSelection{}); err != nil {
		return err
	}
	return db.Exec("CREATE UNIQUE INDEX IF NOT EXISTS idx_single_administrator ON users(role) WHERE role = 'admin'").Error
}

// EnsureAdministrator replaces only the legacy shared demo password.
func (store *Store) EnsureAdministrator(password string) error {
	return store.ORM.Transaction(func(tx *gorm.DB) error {
		var user model.User
		err := tx.Where("role = ?", model.RoleAdmin).First(&user).Error
		if err == nil {
			if user.Username != "lure" {
				return errors.New("administrator username must be lure")
			}
			if bcrypt.CompareHashAndPassword([]byte(user.PasswordHash), []byte(legacyDemoPassword)) != nil {
				return nil
			}
		} else if !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}
		if len(strings.TrimSpace(password)) < 16 || len(password) > 72 {
			return errors.New("set ADMIN_PASSWORD to a unique password of 16–72 bytes")
		}
		hash, err := auth.HashPassword(password)
		if err != nil {
			return err
		}
		if user.ID != "" {
			if err := tx.Model(&user).Update("password_hash", hash).Error; err != nil {
				return err
			}
			return tx.Where("user_id = ?", user.ID).Delete(&model.Session{}).Error
		}
		return tx.Create(&model.User{Username: "lure", Email: "lure@admin.local", PasswordHash: hash, Role: model.RoleAdmin}).Error
	})
}
