package httpapi

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"net/mail"
	"strconv"
	"strings"
	"unicode"

	"gorm.io/gorm"
	"lure.local/server/internal/ai"
	"lure.local/server/internal/audit"
	"lure.local/server/internal/auth"
	"lure.local/server/internal/model"
)

func (handler adminHandler) accounts(w http.ResponseWriter, r *http.Request) {
	page, _ := strconv.Atoi(r.URL.Query().Get("page"))
	if page < 1 {
		page = 1
	}
	if page > 100000 {
		page = 100000
	}
	query := handler.db.WithContext(r.Context()).Model(&model.User{}).Where("role IN ?", []string{model.RoleStudent, model.RoleTeacher})
	if role := r.URL.Query().Get("role"); role != "" {
		query = query.Where("role = ?", role)
	}
	if search := strings.TrimSpace(r.URL.Query().Get("q")); search != "" {
		query = query.Where("username LIKE ? OR email LIKE ?", "%"+search+"%", "%"+search+"%")
	}
	var total int64
	var users []model.User
	if err := query.Count(&total).Error; err != nil {
		writeInternalError(w, r)
		return
	}
	if err := query.Order("created_at DESC, id ASC").Offset((page - 1) * 50).Limit(50).Find(&users).Error; err != nil {
		writeInternalError(w, r)
		return
	}
	writeJSON(w, 200, map[string]any{"items": users, "total": total, "page": page})
}

func validateRoster(items []ai.RosterAccount) ([]ai.RosterAccount, error) {
	if len(items) == 0 || len(items) > 100 {
		return nil, errors.New("每批需要 1–100 个账号")
	}
	logins := map[string]bool{}
	for i := range items {
		p := &items[i]
		p.Username = strings.ToLower(strings.TrimSpace(p.Username))
		p.Email = strings.ToLower(strings.TrimSpace(p.Email))
		if p.Role != model.RoleStudent && p.Role != model.RoleTeacher {
			return nil, fmt.Errorf("第 %d 行角色只能是学生或教师", i+1)
		}
		if len(p.Username) == 0 || len(p.Username) > 64 || strings.ContainsAny(p.Username, "@,;\"'\\/") || strings.IndexFunc(p.Username, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }) >= 0 {
			return nil, fmt.Errorf("第 %d 行账号格式不正确（1–64字节，不能包含空格、@或分隔符）", i+1)
		}
		if p.Username == "lure" {
			return nil, errors.New("lure 是管理员保留账号")
		}
		if p.Email == "" {
			p.Email = p.Username + "@accounts.lure.local"
		}
		address, err := mail.ParseAddress(p.Email)
		if err != nil || address.Address != p.Email || len(p.Email) > 255 {
			return nil, fmt.Errorf("第 %d 行邮箱格式不正确", i+1)
		}
		for _, login := range []string{p.Username, p.Email} {
			if logins[login] {
				return nil, fmt.Errorf("第 %d 行账号或邮箱重复", i+1)
			}
			logins[login] = true
		}
	}
	return items, nil
}

func (handler adminHandler) createAccounts(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Accounts []ai.RosterAccount `json:"accounts"`
	}
	if !decodeJSON(w, r, &input) {
		return
	}
	items, err := validateRoster(input.Accounts)
	if err != nil {
		writeError(w, r, 400, "invalid_accounts", err.Error())
		return
	}
	type credential struct {
		Username string `json:"username"`
		Email    string `json:"email"`
		Role     string `json:"role"`
		Password string `json:"password"`
	}
	credentials := make([]credential, 0, len(items))
	users := make([]model.User, 0, len(items))
	logins := []string{}
	for _, p := range items {
		raw := make([]byte, 10)
		if _, err := rand.Read(raw); err != nil {
			writeInternalError(w, r)
			return
		}
		password := hex.EncodeToString(raw)
		hash, err := auth.HashPassword(password)
		if err != nil {
			writeInternalError(w, r)
			return
		}
		users = append(users, model.User{Username: p.Username, Email: p.Email, Role: p.Role, PasswordHash: hash})
		credentials = append(credentials, credential{p.Username, p.Email, p.Role, password})
		logins = append(logins, p.Username, p.Email)
	}
	actor, _ := auth.UserFromContext(r.Context())
	conflict := errors.New("account conflict")
	err = handler.db.WithContext(r.Context()).Transaction(func(tx *gorm.DB) error {
		var count int64
		if err := tx.Model(&model.User{}).Where("username IN ? OR email IN ?", logins, logins).Count(&count).Error; err != nil {
			return err
		}
		if count > 0 {
			return conflict
		}
		if err := tx.Create(&users).Error; err != nil {
			return err
		}
		return audit.Record(r.Context(), tx, &actor.ID, "admin.accounts.create", "user", "", fmt.Sprintf("count=%d", len(users)))
	})
	if errors.Is(err, conflict) {
		writeError(w, r, 409, "account_conflict", "名单包含已存在的账号或邮箱（包括已停用账号），本批未创建任何账号")
		return
	}
	if err != nil {
		writeInternalError(w, r)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, 201, map[string]any{"items": credentials})
}

func (handler adminHandler) setAccountStatus(w http.ResponseWriter, r *http.Request) {
	var input struct {
		IDs      []string `json:"ids"`
		Disabled *bool    `json:"disabled"`
	}
	if !decodeJSON(w, r, &input) {
		return
	}
	if input.Disabled == nil || len(input.IDs) == 0 || len(input.IDs) > 100 {
		writeError(w, r, 400, "invalid_accounts", "请选择 1–100 个师生账号")
		return
	}
	seen := map[string]bool{}
	for _, id := range input.IDs {
		if seen[id] {
			writeError(w, r, 400, "invalid_accounts", "账号不能重复")
			return
		}
		seen[id] = true
	}
	actor, _ := auth.UserFromContext(r.Context())
	invalid := errors.New("invalid account selection")
	err := handler.db.WithContext(r.Context()).Transaction(func(tx *gorm.DB) error {
		var count int64
		query := tx.Model(&model.User{}).Where("id IN ? AND role IN ?", input.IDs, []string{model.RoleStudent, model.RoleTeacher})
		if err := query.Count(&count).Error; err != nil {
			return err
		}
		if count != int64(len(input.IDs)) {
			return invalid
		}
		if err := tx.Model(&model.User{}).Where("users.id IN ? AND role IN ?", input.IDs, []string{model.RoleStudent, model.RoleTeacher}).Update("disabled", *input.Disabled).Error; err != nil {
			return err
		}
		if *input.Disabled {
			if err := tx.Where("user_id IN ?", input.IDs).Delete(&model.Session{}).Error; err != nil {
				return err
			}
		}
		return audit.Record(r.Context(), tx, &actor.ID, "admin.accounts.status", "user", "", fmt.Sprintf("count=%d disabled=%t", count, *input.Disabled))
	})
	if errors.Is(err, invalid) {
		writeError(w, r, 400, "invalid_accounts", "所选账号不存在或包含管理员，本批未修改")
		return
	}
	if err != nil {
		writeInternalError(w, r)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (handler adminHandler) parseRoster(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Text string `json:"text"`
		Role string `json:"role"`
	}
	if !decodeJSON(w, r, &input) {
		return
	}
	items, err := handler.ai.ParseRoster(r.Context(), input.Text, input.Role)
	if err != nil {
		writeAIError(w, r, err)
		return
	}
	writeJSON(w, 200, map[string]any{"accounts": items})
}

func (handler adminHandler) presets(w http.ResponseWriter, r *http.Request) {
	if handler.configuration == nil {
		writeError(w, r, 503, "configuration_unavailable", "模型配置暂不可用")
		return
	}
	items, selected, err := handler.configuration.Presets(r.Context())
	if err != nil {
		writeError(w, r, 503, "configuration_unavailable", "请检查服务器预设模型配置")
		return
	}
	writeJSON(w, 200, map[string]any{"items": items, "selected": selected})
}

func (handler adminHandler) selectPreset(w http.ResponseWriter, r *http.Request) {
	var input struct {
		ID string `json:"id"`
	}
	if !decodeJSON(w, r, &input) {
		return
	}
	if handler.configuration == nil {
		writeError(w, r, 503, "configuration_unavailable", "模型配置暂不可用")
		return
	}
	actor, _ := auth.UserFromContext(r.Context())
	if err := handler.configuration.SelectPreset(r.Context(), actor.ID, input.ID); err != nil {
		writeError(w, r, 400, "invalid_preset", "该预设不存在或尚未完成配置，当前模型未更改")
		return
	}
	handler.presets(w, r)
}
