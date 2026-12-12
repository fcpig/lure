package httpapi

import (
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"strings"

	"github.com/go-chi/chi/v5/middleware"
)

func allowedOriginGuard(origins []string) func(http.Handler) http.Handler {
	allowed := make(map[string]struct{}, len(origins))
	for _, origin := range origins {
		allowed[strings.TrimRight(strings.TrimSpace(origin), "/")] = struct{}{}
	}
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
			if request.Method == http.MethodGet || request.Method == http.MethodHead || request.Method == http.MethodOptions {
				next.ServeHTTP(writer, request)
				return
			}
			origin := strings.TrimRight(strings.TrimSpace(request.Header.Get("Origin")), "/")
			if origin == "null" {
				// Referrer-Policy: no-referrer also suppresses Origin on native
				// POST forms, even when the document is actually same-origin.
				// Fetch Metadata retains that distinction and cannot be set by
				// page script. Only accept same-origin form navigations; opaque
				// sandboxes, cross-site redirects and missing metadata still fail.
				// Never whitelist "null": it is shared by untrusted origins.
				if request.Method == http.MethodPost &&
					request.Header.Get("Sec-Fetch-Site") == "same-origin" &&
					request.Header.Get("Sec-Fetch-Mode") == "navigate" {
					next.ServeHTTP(writer, request)
					return
				}
				rejectOrigin(writer, request, "opaque_origin_without_same_origin_navigation")
				return
			}
			if origin != "" {
				// Same-origin requests (browser Origin matches the request
				// Host) are always trusted; this keeps the single-binary
				// deployment working on any host/IP without extra config.
				if _, ok := allowed[origin]; !ok && !sameOrigin(origin, request.Host) {
					rejectOrigin(writer, request, "untrusted_origin")
					return
				}
				next.ServeHTTP(writer, request)
				return
			}
			// Preserve support for non-browser clients and older browsers
			// without Origin, but reject cross-origin browser requests when
			// Fetch Metadata identifies them. Missing Origin is not "null".
			switch request.Header.Get("Sec-Fetch-Site") {
			case "", "same-origin", "none":
				next.ServeHTTP(writer, request)
			default:
				rejectOrigin(writer, request, "cross_origin_without_origin")
			}
		})
	}
}

func rejectOrigin(writer http.ResponseWriter, request *http.Request, reason string) {
	// Log only routing and origin metadata, never cookies, form passwords,
	// request bodies or query strings. The request ID ties this to the 403.
	slog.WarnContext(request.Context(), "request origin rejected",
		"requestId", middleware.GetReqID(request.Context()),
		"reason", reason,
		"method", request.Method,
		"path", request.URL.Path,
		"host", request.Host,
		"origin", request.Header.Get("Origin"),
		"fetchSite", request.Header.Get("Sec-Fetch-Site"),
		"fetchMode", request.Header.Get("Sec-Fetch-Mode"))
	writeError(writer, request, http.StatusForbidden, "origin_forbidden", "请求来源不受信任")
}

func sameOrigin(origin, host string) bool {
	parsed, err := url.Parse(origin)
	if err != nil || parsed.User != nil || parsed.Host == "" || parsed.Path != "" || parsed.RawQuery != "" || parsed.Fragment != "" {
		return false
	}
	if parsed.Scheme != "http" && parsed.Scheme != "https" {
		return false
	}
	requestHost := strings.TrimSpace(host)
	if requestHost == "" {
		return false
	}
	originHostname := strings.ToLower(parsed.Hostname())
	originPort := parsed.Port()
	if originPort == "" {
		originPort = defaultPort(parsed.Scheme)
	}
	requestHostname := requestHost
	requestPort := ""
	if parsedRequestHost, parsedRequestPort, splitErr := net.SplitHostPort(requestHost); splitErr == nil {
		requestHostname = parsedRequestHost
		requestPort = parsedRequestPort
	} else if strings.HasPrefix(requestHost, "[") && strings.HasSuffix(requestHost, "]") {
		requestHostname = strings.Trim(requestHost, "[]")
	}
	requestHostname = strings.ToLower(strings.Trim(requestHostname, "[]"))
	if requestPort == "" {
		// An HTTP Host without a port represents the externally visible
		// default port. The reverse proxy should preserve a non-default port.
		requestPort = defaultPort(parsed.Scheme)
	}
	return originHostname == requestHostname && originPort == requestPort
}

func defaultPort(scheme string) string {
	if scheme == "https" {
		return "443"
	}
	return "80"
}
