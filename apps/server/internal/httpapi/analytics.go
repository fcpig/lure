package httpapi

import (
	"encoding/csv"
	"net/http"
	"strconv"

	"github.com/go-chi/chi/v5"
	"lure.local/server/internal/auth"
)

func (handler classHandler) analytics(writer http.ResponseWriter, request *http.Request) {
	actor, _ := auth.UserFromContext(request.Context())
	result, err := handler.service.Analytics(request.Context(), actor, chi.URLParam(request, "classId"))
	if err != nil {
		writeClassError(writer, request, err)
		return
	}
	writeJSON(writer, http.StatusOK, result)
}

func (handler classHandler) analyticsCSV(writer http.ResponseWriter, request *http.Request) {
	actor, _ := auth.UserFromContext(request.Context())
	result, err := handler.service.Analytics(request.Context(), actor, chi.URLParam(request, "classId"))
	if err != nil {
		writeClassError(writer, request, err)
		return
	}
	writer.Header().Set("Content-Type", "text/csv; charset=utf-8")
	writer.Header().Set("Content-Disposition", `attachment; filename="class-analytics.csv"`)
	_, _ = writer.Write([]byte{0xEF, 0xBB, 0xBF})
	output := csv.NewWriter(writer)
	_ = output.Write([]string{"用户名", "完成题目数", "错误提交数"})
	for _, student := range result.Students {
		_ = output.Write([]string{student.Username, strconv.Itoa(student.SolvedCount), strconv.Itoa(student.WrongSubmissions)})
	}
	output.Flush()
}
