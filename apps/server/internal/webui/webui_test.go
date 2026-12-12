package webui

import (
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"testing/fstest"
)

func testAssets() fstest.MapFS {
	return fstest.MapFS{
		"index.html":           {Data: []byte("<html>home</html>")},
		"login/index.html":     {Data: []byte("<html>login</html>")},
		"404.html":             {Data: []byte("<html>404</html>")},
		"_next/static/app.js":  {Data: []byte("console.log(1)")},
		"_next/static/app.css": {Data: []byte("body{}")},
		"favicon.svg":          {Data: []byte("<svg/>")},
	}
}

func serve(assets fstest.MapFS, target string) *httptest.ResponseRecorder {
	request := httptest.NewRequest(http.MethodGet, target, nil)
	response := httptest.NewRecorder()
	serveFromFS(response, request, assets)
	return response
}

func TestServeFromFSRoutes(t *testing.T) {
	assets := testAssets()
	cases := []struct {
		target string
		status int
		body   string
		cache  string
	}{
		{target: "/", status: http.StatusOK, body: "<html>home</html>"},
		{target: "/login/", status: http.StatusOK, body: "<html>login</html>"},
		{target: "/login", status: http.StatusOK, body: "<html>login</html>"},
		{target: "/_next/static/app.js", status: http.StatusOK, body: "console.log(1)", cache: "public, max-age=31536000, immutable"},
		{target: "/_next/static/app.css", status: http.StatusOK, body: "body{}", cache: "public, max-age=31536000, immutable"},
		{target: "/favicon.svg", status: http.StatusOK, body: "<svg/>"},
		{target: "/missing-page", status: http.StatusNotFound, body: "<html>404</html>"},
		// Path traversal must not escape the embedded tree.
		{target: "/../etc/passwd", status: http.StatusNotFound, body: "<html>404</html>"},
		{target: "/_next/../../etc/passwd", status: http.StatusNotFound, body: "<html>404</html>"},
	}
	for _, testCase := range cases {
		response := serve(assets, testCase.target)
		if response.Code != testCase.status {
			t.Errorf("GET %s status = %d, want %d", testCase.target, response.Code, testCase.status)
		}
		if body := response.Body.String(); body != testCase.body {
			t.Errorf("GET %s body = %q, want %q", testCase.target, body, testCase.body)
		}
		expectedCache := testCase.cache
		if expectedCache == "" {
			expectedCache = "no-cache"
		}
		if cache := response.Header().Get("Cache-Control"); cache != expectedCache {
			t.Errorf("GET %s Cache-Control = %q, want %q", testCase.target, cache, expectedCache)
		}
	}
}

func TestServeFromFSHeadRequest(t *testing.T) {
	request := httptest.NewRequest(http.MethodHead, "/", nil)
	response := httptest.NewRecorder()
	serveFromFS(response, request, testAssets())
	if response.Code != http.StatusOK {
		t.Fatalf("HEAD / status = %d, want 200", response.Code)
	}
	if body := response.Body.String(); body != "" {
		t.Fatalf("HEAD / body = %q, want empty", body)
	}
	if length := response.Header().Get("Content-Length"); length == "" {
		t.Fatal("HEAD / missing Content-Length")
	}
}

func TestServeFromFSPostRejected(t *testing.T) {
	request := httptest.NewRequest(http.MethodPost, "/login/", nil)
	response := httptest.NewRecorder()
	serveFromFS(response, request, testAssets())
	if response.Code != http.StatusMethodNotAllowed {
		t.Fatalf("POST /login/ status = %d, want 405", response.Code)
	}
}

func TestServeFromFSNotBundled(t *testing.T) {
	// Only the .gitkeep placeholder exists, mirroring a backend-only build.
	assets := fstest.MapFS{".gitkeep": {Data: []byte("")}}
	response := serve(assets, "/")
	if response.Code != http.StatusServiceUnavailable {
		t.Fatalf("GET / status = %d, want 503", response.Code)
	}
	if body := response.Body.String(); body != notBundledHTML {
		t.Fatalf("GET / body = %q, want notBundledHTML", body)
	}
}

func TestMountDispatchesAPI(t *testing.T) {
	api := http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		_, _ = io.WriteString(writer, "api:"+request.URL.Path)
	})
	handler := Mount(api)
	for _, target := range []string{"/api", "/api/v1/health", "/api/v1/auth/login"} {
		request := httptest.NewRequest(http.MethodGet, target, nil)
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, request)
		if response.Code != http.StatusOK || response.Body.String() != "api:"+target {
			t.Errorf("GET %s was not dispatched to the API handler (code %d, body %q)", target, response.Code, response.Body.String())
		}
	}
}

func TestMountServesStaticForNonAPI(t *testing.T) {
	request := httptest.NewRequest(http.MethodGet, "/", nil)
	response := httptest.NewRecorder()
	// Mount uses the embedded dist; accept bundled (200) or placeholder (503).
	serveStatic(response, request)
	if response.Code != http.StatusOK && response.Code != http.StatusServiceUnavailable {
		t.Fatalf("GET / through Mount status = %d, want 200 or 503", response.Code)
	}
	if frameOptions := response.Header().Get("X-Frame-Options"); frameOptions != "DENY" {
		t.Fatalf("X-Frame-Options = %q, want DENY", frameOptions)
	}
	if csp := response.Header().Get("Content-Security-Policy"); csp != "frame-ancestors 'none'; base-uri 'self'" {
		t.Fatalf("Content-Security-Policy = %q", csp)
	}
}

func TestSiteURL(t *testing.T) {
	cases := map[string]string{
		"":               "http://localhost:8080/",
		":8080":          "http://localhost:8080/",
		"0.0.0.0:9000":   "http://localhost:9000/",
		"127.0.0.1:8080": "http://127.0.0.1:8080/",
		"192.168.1.5:80": "http://192.168.1.5:80/",
	}
	for addr, want := range cases {
		if got := SiteURL(addr); got != want {
			t.Errorf("SiteURL(%q) = %q, want %q", addr, got, want)
		}
	}
}
