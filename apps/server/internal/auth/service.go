package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"strings"
	"time"

	"golang.org/x/crypto/bcrypt"
	"gorm.io/gorm"
	"lure.local/server/internal/audit"
	"lure.local/server/internal/model"
)

var (
	ErrInvalidCredentials = errors.New("invalid credentials")
	ErrDisabled           = errors.New("user disabled")
	ErrRateLimited        = errors.New("login rate limited")
	ErrUnauthenticated    = errors.New("unauthenticated")
)

type Service struct {
	db         *gorm.DB
	sessionTTL time.Duration
	limiter    *LoginLimiter
	now        func() time.Time
	dummyHash  []byte
}

func NewService(db *gorm.DB, sessionTTL time.Duration) *Service {
	dummyHash, _ := bcrypt.GenerateFromPassword([]byte("not-a-valid-login-password"), bcrypt.DefaultCost)
	return &Service{
		db:         db,
		sessionTTL: sessionTTL,
		limiter:    NewLoginLimiter(5, 15*time.Minute),
		now:        time.Now,
		dummyHash:  dummyHash,
	}
}

func HashPassword(password string) (string, error) {
	if len(password) < 10 || len(password) > 72 {
		return "", errors.New("password must contain 10 to 72 bytes")
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	return string(hash), err
}

func (service *Service) Login(ctx context.Context, key, login, password string) (model.User, string, error) {
	return service.login(ctx, key, login, password, "")
}

// LoginReplacingSession creates a new session and, in the same transaction,
// invalidates the session credential that the browser presented with the login
// request. Browsers share cookies across their tabs, so this prevents the
// previous credential from remaining usable after an account switch.
func (service *Service) LoginReplacingSession(ctx context.Context, key, login, password, previousToken string) (model.User, string, error) {
	return service.login(ctx, key, login, password, previousToken)
}

func (service *Service) login(ctx context.Context, key, login, password, previousToken string) (model.User, string, error) {
	normalized := strings.ToLower(strings.TrimSpace(login))
	limitKey := key + "\x00" + normalized
	if !service.limiter.Allow(limitKey, service.now()) {
		return model.User{}, "", ErrRateLimited
	}

	var user model.User
	result := service.db.WithContext(ctx).
		Where("username = ? OR email = ?", normalized, normalized).
		First(&user)
	if errors.Is(result.Error, gorm.ErrRecordNotFound) {
		_ = bcrypt.CompareHashAndPassword(service.dummyHash, []byte(password))
		service.limiter.Fail(limitKey, service.now())
		return model.User{}, "", ErrInvalidCredentials
	}
	if result.Error != nil {
		return model.User{}, "", result.Error
	}
	if bcrypt.CompareHashAndPassword([]byte(user.PasswordHash), []byte(password)) != nil {
		service.limiter.Fail(limitKey, service.now())
		return model.User{}, "", ErrInvalidCredentials
	}
	if user.Disabled {
		service.limiter.Fail(limitKey, service.now())
		return model.User{}, "", ErrDisabled
	}

	token, tokenHash, err := newToken()
	if err != nil {
		return model.User{}, "", err
	}
	session := model.Session{
		UserID:    user.ID,
		TokenHash: tokenHash,
		ExpiresAt: service.now().Add(service.sessionTTL),
	}
	if err := service.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if previousToken != "" {
			if err := tx.Where("token_hash = ?", hashToken(previousToken)).Delete(&model.Session{}).Error; err != nil {
				return err
			}
		}
		// Sessions are operational data, not audit history. Purge expired rows
		// during the write transaction we already need for this login.
		if err := tx.Where("expires_at <= ?", service.now()).Delete(&model.Session{}).Error; err != nil {
			return err
		}
		if err := tx.Create(&session).Error; err != nil {
			return err
		}
		return audit.Record(ctx, tx, &user.ID, "auth.login", "user", user.ID, "success")
	}); err != nil {
		return model.User{}, "", err
	}
	service.limiter.Success(limitKey)
	return user, token, nil
}

func (service *Service) CurrentUser(ctx context.Context, token string) (model.User, error) {
	if token == "" {
		return model.User{}, ErrUnauthenticated
	}
	var user model.User
	if err := service.db.WithContext(ctx).
		Model(&model.User{}).
		Select("users.*").
		Joins("JOIN sessions ON sessions.user_id = users.id").
		Where("sessions.token_hash = ? AND sessions.expires_at > ? AND users.disabled = ?", hashToken(token), service.now(), false).
		First(&user).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return model.User{}, ErrUnauthenticated
		}
		return model.User{}, err
	}
	return user, nil
}

func (service *Service) Logout(ctx context.Context, token string) error {
	if token == "" {
		return nil
	}
	return service.db.WithContext(ctx).Where("token_hash = ?", hashToken(token)).Delete(&model.Session{}).Error
}

func (service *Service) SessionTTL() time.Duration {
	return service.sessionTTL
}

func newToken() (string, string, error) {
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return "", "", err
	}
	token := hex.EncodeToString(raw)
	return token, hashToken(token), nil
}

func hashToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}
