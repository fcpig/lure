// Package webui embeds the exported Next.js frontend into the Go binary so a
// single executable can serve both the site and the API (all-in-one deploy).
package webui

import (
	"embed"
	"fmt"
	"io"
	"io/fs"
	"mime"
	"net"
	"net/http"
	"path"
	"strconv"
	"strings"
)

//go:embed all:dist
var distFS embed.FS

// notBundledHTML is shown when the binary was built without web assets
// (a plain `go build` during backend-only development).
const notBundledHTML = `<!doctype html>
<html lang="zh-CN">
<head><meta charset="utf-8"><title>Lure</title></head>
<body style="font-family: system-ui, sans-serif; padding: 3rem; text-align: center;">
<h1>前端资源未打包</h1>
<p>当前二进制不包含 Web 前端。请在项目根目录运行 <code>pnpm build:release</code> 生成单文件版本。</p>
<p>API 仍可用：<code>/api/v1/health</code></p>
</body>
</html>`

func init() {
	// Windows resolves some modern web MIME types from the registry only.
	for extension, mediaType := range map[string]string{
		".mjs":         "text/javascript; charset=utf-8",
		".webmanifest": "application/manifest+json",
		".woff2":       "font/woff2",
		".woff":        "font/woff",
	} {
		_ = mime.AddExtensionType(extension, mediaType)
	}
}

// Mount returns a handler that dispatches /api requests to the API router and
// serves the embedded frontend for everything else, so the release binary
// exposes one port for both site and API.
func Mount(api http.Handler) http.Handler {
	return http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.URL.Path == "/api" || strings.HasPrefix(request.URL.Path, "/api/") {
			api.ServeHTTP(writer, request)
			return
		}
		serveStatic(writer, request)
	})
}

func serveStatic(writer http.ResponseWriter, request *http.Request) {
	// The application contains authenticated teacher and student actions. Do
	// not allow an attacker-controlled site to visually overlay or frame it and
	// trick an already signed-in user into clicking those controls.
	writer.Header().Set("X-Frame-Options", "DENY")
	writer.Header().Set("Content-Security-Policy", "frame-ancestors 'none'; base-uri 'self'")
	writer.Header().Set("Referrer-Policy", "strict-origin-when-cross-origin")
	writer.Header().Set("X-Content-Type-Options", "nosniff")
	assets, err := fs.Sub(distFS, "dist")
	if err != nil {
		http.Error(writer, "web assets unavailable", http.StatusInternalServerError)
		return
	}
	serveFromFS(writer, request, assets)
}

// serveFromFS serves a Next.js static export produced with trailingSlash:
// - /              -> index.html
// - /login/        -> login/index.html (and /login also resolves to it)
// - /_next/...     -> exact file, content-addressed assets get immutable cache
// - anything else  -> 404.html with 404 status
func serveFromFS(writer http.ResponseWriter, request *http.Request, assets fs.FS) {
	if request.Method != http.MethodGet && request.Method != http.MethodHead {
		writer.Header().Set("Allow", "GET, HEAD")
		http.Error(writer, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	name := strings.Trim(path.Clean("/"+request.URL.Path), "/")
	var candidates []string
	if name == "" {
		candidates = []string{"index.html"}
	} else {
		candidates = []string{name, path.Join(name, "index.html"), name + ".html"}
	}
	for _, candidate := range candidates {
		if !isRegularFile(assets, candidate) {
			continue
		}
		serveAsset(writer, request, assets, candidate, http.StatusOK)
		return
	}
	if isRegularFile(assets, "404.html") {
		serveAsset(writer, request, assets, "404.html", http.StatusNotFound)
		return
	}
	if isRegularFile(assets, "index.html") {
		http.NotFound(writer, request)
		return
	}
	writer.Header().Set("Content-Type", "text/html; charset=utf-8")
	writer.Header().Set("Cache-Control", "no-cache")
	writer.WriteHeader(http.StatusServiceUnavailable)
	if request.Method != http.MethodHead {
		_, _ = io.WriteString(writer, notBundledHTML)
	}
}

func isRegularFile(assets fs.FS, name string) bool {
	file, err := assets.Open(name)
	if err != nil {
		return false
	}
	defer file.Close()
	info, err := file.Stat()
	return err == nil && !info.IsDir()
}

func serveAsset(writer http.ResponseWriter, request *http.Request, assets fs.FS, name string, status int) {
	file, err := assets.Open(name)
	if err != nil {
		http.Error(writer, "not found", http.StatusNotFound)
		return
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil || info.IsDir() {
		http.Error(writer, "not found", http.StatusNotFound)
		return
	}
	contentType := mime.TypeByExtension(path.Ext(name))
	if contentType == "" {
		contentType = "application/octet-stream"
	}
	writer.Header().Set("Content-Type", contentType)
	writer.Header().Set("Cache-Control", cacheControlFor(name))
	writer.Header().Set("Content-Length", strconv.FormatInt(info.Size(), 10))
	writer.WriteHeader(status)
	if request.Method != http.MethodHead {
		_, _ = io.Copy(writer, file)
	}
}

func cacheControlFor(name string) string {
	if strings.HasPrefix(name, "_next/static/") {
		return "public, max-age=31536000, immutable"
	}
	return "no-cache"
}

// SiteURL converts a listen address like ":8080" or "0.0.0.0:8080" into a
// clickable local URL for startup logs.
func SiteURL(addr string) string {
	trimmed := strings.TrimSpace(addr)
	if trimmed == "" {
		return "http://localhost:8080/"
	}
	host, port, err := net.SplitHostPort(trimmed)
	if err != nil {
		return "http://localhost" + trimmed + "/" // ":8080"
	}
	if host == "" || host == "0.0.0.0" || host == "::" {
		host = "localhost"
	}
	return fmt.Sprintf("http://%s:%s/", host, port)
}
