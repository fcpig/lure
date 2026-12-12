package httpapi

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestAllowedOriginGuardSameOrigin(t *testing.T) {
	guard := allowedOriginGuard([]string{"https://lure.example.test"})
	next := http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		writer.WriteHeader(http.StatusOK)
	})

	cases := []struct {
		name   string
		origin string
		host   string
		status int
	}{
		{name: "same-origin http", origin: "http://192.168.1.5:8080", host: "192.168.1.5:8080", status: http.StatusOK},
		{name: "same-origin https behind proxy", origin: "https://lure.example.com", host: "lure.example.com", status: http.StatusOK},
		{name: "same-origin localhost", origin: "http://localhost:8080", host: "localhost:8080", status: http.StatusOK},
		{name: "whitelisted cross-origin", origin: "https://lure.example.test", host: "api.other.com", status: http.StatusOK},
		{name: "foreign origin", origin: "https://evil.example", host: "192.168.1.5:8080", status: http.StatusForbidden},
		{name: "opaque null origin", origin: "null", host: "192.168.1.5:8080", status: http.StatusForbidden},
		{name: "same host different scheme port", origin: "http://192.168.1.5:8080", host: "192.168.1.5:9090", status: http.StatusForbidden},
		{name: "no origin header", origin: "", host: "192.168.1.5:8080", status: http.StatusOK},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			request := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", nil)
			request.Host = testCase.host
			if testCase.origin != "" {
				request.Header.Set("Origin", testCase.origin)
			}
			response := httptest.NewRecorder()
			guard(next).ServeHTTP(response, request)
			if response.Code != testCase.status {
				t.Fatalf("status = %d, want %d", response.Code, testCase.status)
			}
		})
	}
}
