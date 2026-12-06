package gateway

import (
	"bytes"
	_ "embed"
	"errors"
	"html/template"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/dushparra/kpo-2026/hw3/internal/httpx"
	"github.com/dushparra/kpo-2026/hw3/internal/protocol"
)

//go:embed dashboard.html
var dashboardHTML string

var dashboardTemplate = template.Must(template.New("dashboard").Funcs(template.FuncMap{
	"date":        func(t time.Time) string { return t.UTC().Format("02.01.2006, 15:04:05 UTC") },
	"machineDate": func(t time.Time) string { return t.UTC().Format(time.RFC3339) },
	"statusLabel": func(state status) string {
		switch state {
		case passed:
			return "Проверка пройдена"
		case failed:
			return "Проверка не пройдена"
		default:
			return "Ожидает отчёта"
		}
	},
}).Parse(dashboardHTML))

type dashboardData struct {
	Assignment string
	Summary    *assignmentView
	Problem    string
	RequestID  string
}

func (h handler) dashboard(w http.ResponseWriter, r *http.Request) {
	value := strings.TrimSpace(r.URL.Query().Get("assignment_id"))
	data := dashboardData{Assignment: value, RequestID: httpx.RequestID(r.Context())}
	statusCode := http.StatusOK
	if value != "" {
		data.Summary, statusCode, data.Problem = h.dashboardSummary(r, value)
	}
	// Собираем HTML целиком, чтобы при ошибке шаблона вернуть корректный HTTP-ответ.
	var output bytes.Buffer
	if err := dashboardTemplate.Execute(&output, data); err != nil {
		httpx.InternalError(w, r, err)
		return
	}

	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; form-action 'self'; base-uri 'none'; frame-ancestors 'none'")
	w.WriteHeader(statusCode)
	_, _ = w.Write(output.Bytes())
}

func (h handler) dashboardSummary(r *http.Request, value string) (*assignmentView, int, string) {
	assignment, err := protocol.ParseAssignmentID(value)
	if err != nil {
		return nil, http.StatusBadRequest, "Введите корректный ID задания, например hw3."
	}
	summary, err := h.service.summary(r.Context(), assignment)
	if err == nil {
		return &summary, http.StatusOK, ""
	}
	slog.WarnContext(r.Context(), "dashboard summary failed", "request_id", httpx.RequestID(r.Context()), "error", err)
	var downstream *downstreamError
	if errors.As(err, &downstream) {
		status, _, message := upstreamProblem(downstream)
		return nil, status, message + ". Обновите страницу позднее."
	}
	return nil, http.StatusInternalServerError, "Не удалось загрузить сводку."
}
