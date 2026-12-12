package httpapi

import (
	"context"
	"database/sql"
	"net/http"
	"time"
)

type healthHandler struct {
	database *sql.DB
	version  string
}

type livenessHandler struct{ version string }

type readinessHandler struct {
	database *sql.DB
	version  string
}

type healthResponse struct {
	Status   string            `json:"status"`
	Service  string            `json:"service"`
	Version  string            `json:"version"`
	Database string            `json:"database"`
	Checks   map[string]string `json:"checks"`
}

func (handler livenessHandler) ServeHTTP(writer http.ResponseWriter, _ *http.Request) {
	writeJSON(writer, http.StatusOK, healthResponse{
		Status: "ok", Service: "lure-server", Version: handler.version,
		Checks: map[string]string{"process": "ok"},
	})
}

func (handler readinessHandler) ServeHTTP(writer http.ResponseWriter, request *http.Request) {
	ctx, cancel := context.WithTimeout(request.Context(), 2*time.Second)
	defer cancel()
	statusCode, status, databaseStatus := http.StatusOK, "ok", "ok"
	if err := handler.database.PingContext(ctx); err != nil {
		statusCode, status, databaseStatus = http.StatusServiceUnavailable, "degraded", "unavailable"
	}
	writeJSON(writer, statusCode, healthResponse{
		Status: status, Service: "lure-server", Version: handler.version, Database: databaseStatus,
		Checks: map[string]string{"database": databaseStatus},
	})
}

func (handler healthHandler) ServeHTTP(writer http.ResponseWriter, request *http.Request) {
	ctx, cancel := context.WithTimeout(request.Context(), 2*time.Second)
	defer cancel()

	status := "ok"
	databaseStatus := "ok"
	if err := handler.database.PingContext(ctx); err != nil {
		status = "degraded"
		databaseStatus = "unavailable"
	}

	statusCode := http.StatusOK
	if databaseStatus != "ok" {
		statusCode = http.StatusServiceUnavailable
	}
	writeJSON(writer, statusCode, healthResponse{
		Status:   status,
		Service:  "lure-server",
		Version:  handler.version,
		Database: databaseStatus,
		Checks: map[string]string{
			"database": databaseStatus,
		},
	})
}
