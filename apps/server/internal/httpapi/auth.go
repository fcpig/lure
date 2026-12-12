package httpapi

import (
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"strings"
	"time"

	"lure.local/server/internal/auth"
	"lure.local/server/internal/config"
	"lure.local/server/internal/model"
)

type authHandler struct {
	service *auth.Service
	config  config.AuthConfig
}

type loginRequest struct {
	Login    string `json:"login"`
	Password string `json:"password"`
}

type userResponse struct {
	ID       string `json:"id"`
	Username string `json:"username"`
	Email    string `json:"email"`
	Role     string `json:"role"`
}

type loginResponse struct {
	User      userResponse `json:"user"`
	ExpiresAt time.Time    `json:"expiresAt"`
}

type desktopLoginResponse struct {
	User      userResponse `json:"user"`
	Token     string       `json:"token"`
	ExpiresAt time.Time    `json:"expiresAt"`
}

func (handler authHandler) login(writer http.ResponseWriter, request *http.Request) {
	request.Body = http.MaxBytesReader(writer, request.Body, 4<<10)
	decoder := json.NewDecoder(request.Body)
	decoder.DisallowUnknownFields()
	var input loginRequest
	if err := decoder.Decode(&input); err != nil || decoder.Decode(&struct{}{}) != io.EOF || strings.TrimSpace(input.Login) == "" || input.Password == "" {
		writeError(writer, request, http.StatusBadRequest, "invalid_request", "请提供账号和密码")
		return
	}

	previousToken := ""
	if cookie, err := request.Cookie(handler.config.SessionCookieName); err == nil {
		previousToken = cookie.Value
	}
	user, token, err := handler.service.LoginReplacingSession(request.Context(), clientIP(request, handler.config.TrustedProxyCIDRs), input.Login, input.Password, previousToken)
	switch {
	case errors.Is(err, auth.ErrRateLimited):
		writer.Header().Set("Retry-After", "900")
		writeError(writer, request, http.StatusTooManyRequests, "login_rate_limited", "登录尝试过多，请稍后重试")
		return
	case errors.Is(err, auth.ErrInvalidCredentials), errors.Is(err, auth.ErrDisabled):
		writeError(writer, request, http.StatusUnauthorized, "invalid_credentials", "账号或密码错误")
		return
	case err != nil:
		writeError(writer, request, http.StatusInternalServerError, "internal_error", "登录暂时不可用")
		return
	}

	expiresAt := time.Now().Add(handler.service.SessionTTL())
	http.SetCookie(writer, &http.Cookie{
		Name:     handler.config.SessionCookieName,
		Value:    token,
		Path:     "/",
		Expires:  expiresAt,
		MaxAge:   int(handler.service.SessionTTL().Seconds()),
		HttpOnly: true,
		Secure:   handler.config.CookieSecure,
		SameSite: http.SameSiteLaxMode,
	})
	writeJSON(writer, http.StatusOK, loginResponse{User: publicUser(user), ExpiresAt: expiresAt})
}

// desktopLogin returns the same opaque session credential used by the web
// cookie, but in the response body so the native LittleLure process can send
// it as a Bearer token. The token remains server-side hashed and expires by
// the normal session policy.
func (handler authHandler) desktopLogin(writer http.ResponseWriter, request *http.Request) {
	request.Body = http.MaxBytesReader(writer, request.Body, 4<<10)
	decoder := json.NewDecoder(request.Body)
	decoder.DisallowUnknownFields()
	var input loginRequest
	if err := decoder.Decode(&input); err != nil || decoder.Decode(&struct{}{}) != io.EOF || strings.TrimSpace(input.Login) == "" || input.Password == "" {
		writeError(writer, request, http.StatusBadRequest, "invalid_request", "请提供账号和密码")
		return
	}
	user, token, err := handler.service.Login(request.Context(), clientIP(request, handler.config.TrustedProxyCIDRs), input.Login, input.Password)
	switch {
	case errors.Is(err, auth.ErrRateLimited):
		writer.Header().Set("Retry-After", "900")
		writeError(writer, request, http.StatusTooManyRequests, "login_rate_limited", "登录尝试过多，请稍后重试")
		return
	case errors.Is(err, auth.ErrInvalidCredentials), errors.Is(err, auth.ErrDisabled):
		writeError(writer, request, http.StatusUnauthorized, "invalid_credentials", "账号或密码错误")
		return
	case err != nil:
		writeInternalError(writer, request)
		return
	}
	expiresAt := time.Now().Add(handler.service.SessionTTL())
	writer.Header().Set("Cache-Control", "no-store")
	writeJSON(writer, http.StatusOK, desktopLoginResponse{User: publicUser(user), Token: token, ExpiresAt: expiresAt})
}

func clientIP(request *http.Request, trustedProxyCIDRs []string) string {
	remoteAddr := strings.TrimSpace(request.RemoteAddr)
	if host, _, err := net.SplitHostPort(remoteAddr); err == nil {
		remoteAddr = host
	}
	remoteIP := net.ParseIP(remoteAddr)
	if remoteIP == nil || !isTrustedProxy(remoteIP, trustedProxyCIDRs) {
		return remoteAddr
	}

	forwarded := strings.Split(request.Header.Get("X-Forwarded-For"), ",")
	current := remoteIP
	for index := len(forwarded) - 1; index >= 0; index-- {
		candidate := net.ParseIP(strings.TrimSpace(forwarded[index]))
		if candidate == nil {
			return remoteAddr
		}
		current = candidate
		if !isTrustedProxy(current, trustedProxyCIDRs) {
			return current.String()
		}
	}
	return current.String()
}

func isTrustedProxy(ip net.IP, trustedProxyCIDRs []string) bool {
	for _, cidr := range trustedProxyCIDRs {
		_, network, err := net.ParseCIDR(cidr)
		if err == nil && network.Contains(ip) {
			return true
		}
	}
	return false
}

func (handler authHandler) logout(writer http.ResponseWriter, request *http.Request) {
	cookie, _ := request.Cookie(handler.config.SessionCookieName)
	token := bearerToken(request)
	if cookie != nil {
		token = cookie.Value
	}
	if token != "" {
		if err := handler.service.Logout(request.Context(), token); err != nil {
			// Keep the cookie so the client still holds the token it needs
			// to retry. Clearing it here while the server-side session
			// survives would strand a live session nobody can revoke, and
			// reporting success would claim a stolen token is dead when it
			// is not.
			writeInternalError(writer, request)
			return
		}
	}
	http.SetCookie(writer, &http.Cookie{
		Name:     handler.config.SessionCookieName,
		Value:    "",
		Path:     "/",
		MaxAge:   -1,
		HttpOnly: true,
		Secure:   handler.config.CookieSecure,
		SameSite: http.SameSiteLaxMode,
	})
	writer.WriteHeader(http.StatusNoContent)
}

func (handler authHandler) me(writer http.ResponseWriter, request *http.Request) {
	user, ok := auth.UserFromContext(request.Context())
	if !ok {
		writeError(writer, request, http.StatusUnauthorized, "unauthenticated", "请先登录")
		return
	}
	writeJSON(writer, http.StatusOK, publicUser(user))
}

func (handler authHandler) authenticate(next http.Handler) http.Handler {
	return http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		token := bearerToken(request)
		if token == "" {
			cookie, err := request.Cookie(handler.config.SessionCookieName)
			if err == nil {
				token = cookie.Value
			}
		}
		if token == "" {
			writeError(writer, request, http.StatusUnauthorized, "unauthenticated", "请先登录")
			return
		}
		user, err := handler.service.CurrentUser(request.Context(), token)
		if err != nil {
			if errors.Is(err, auth.ErrUnauthenticated) {
				writeError(writer, request, http.StatusUnauthorized, "unauthenticated", "登录已失效，请重新登录")
				return
			}
			writeError(writer, request, http.StatusInternalServerError, "internal_error", "会话验证暂时不可用")
			return
		}
		next.ServeHTTP(writer, request.WithContext(auth.WithUser(request.Context(), user)))
	})
}

func bearerToken(request *http.Request) string {
	header := strings.TrimSpace(request.Header.Get("Authorization"))
	if len(header) < 8 || !strings.EqualFold(header[:7], "Bearer ") {
		return ""
	}
	return strings.TrimSpace(header[7:])
}

func requireRoles(roles ...string) func(http.Handler) http.Handler {
	allowed := make(map[string]struct{}, len(roles))
	for _, role := range roles {
		allowed[role] = struct{}{}
	}
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
			user, ok := auth.UserFromContext(request.Context())
			if !ok {
				writeError(writer, request, http.StatusUnauthorized, "unauthenticated", "请先登录")
				return
			}
			if _, ok := allowed[user.Role]; !ok {
				writeError(writer, request, http.StatusForbidden, "forbidden", "当前角色无权执行此操作")
				return
			}
			next.ServeHTTP(writer, request)
		})
	}
}

func publicUser(user model.User) userResponse {
	return userResponse{ID: user.ID, Username: user.Username, Email: user.Email, Role: user.Role}
}
