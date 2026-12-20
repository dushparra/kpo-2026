package platform

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"mime"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/dushparra/kpo-2026/hw4/internal/value"
	"github.com/jackc/pgx/v5/pgconn"
)

type requestKey struct{}

func RequestID(ctx context.Context) string {
	id, _ := ctx.Value(requestKey{}).(string)
	return id
}

type Problem struct {
	Code      string `json:"code"`
	Message   string `json:"message"`
	RequestID string `json:"request_id"`
}

func JSON(w http.ResponseWriter, status int, data any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(data); err != nil {
		slog.Debug("write response", "error", err)
	}
}
func Error(w http.ResponseWriter, r *http.Request, err error) {
	status, code, message := http.StatusInternalServerError, "internal_error", "Внутренняя ошибка сервиса"
	var tooLarge *http.MaxBytesError
	var connect *pgconn.ConnectError
	var network net.Error
	var database *pgconn.PgError
	switch {
	case errors.As(err, &tooLarge):
		status, code, message = 413, "body_too_large", "Тело запроса слишком большое"
	case errors.Is(err, value.ErrInvalid):
		status, code, message = 400, "invalid_request", "Проверьте user_id, Idempotency-Key и данные запроса"
	case errors.Is(err, value.ErrNotFound):
		status, code, message = 404, "not_found", "Объект не найден"
	case errors.Is(err, value.ErrConflict):
		status, code, message = 409, "conflict", "Объект уже существует или ключ использован с другими данными"
	case errors.Is(err, context.DeadlineExceeded):
		status, code, message = 504, "timeout", "Сервис не успел обработать запрос"
	case errors.As(err, &connect) || errors.As(err, &network):
		status, code, message = 503, "unavailable", "Сервис временно недоступен"
	case errors.As(err, &database) && (strings.HasPrefix(database.Code, "08") || database.Code == "57P01" || database.Code == "57P02" || database.Code == "57P03" || database.Code == "53300" || database.Code == "40001" || database.Code == "40P01"):
		status, code, message = 503, "unavailable", "Сервис временно недоступен"
	}
	if status >= 500 {
		slog.ErrorContext(r.Context(), "request failed", "request_id", RequestID(r.Context()), "error", err)
	}
	JSON(w, status, Problem{code, message, RequestID(r.Context())})
}

func User(r *http.Request) (value.UserID, error) { return value.ParseUserID(r.Header.Get("X-User-ID")) }
func Key(r *http.Request) (value.Key, error)     { return value.ParseKey(r.Header.Get("Idempotency-Key")) }
func ReadJSON(w http.ResponseWriter, r *http.Request, target any) error {
	media, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || media != "application/json" {
		return value.ErrInvalid
	}
	r.Body = http.MaxBytesReader(w, r.Body, 16<<10)
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	if err = decoder.Decode(target); err != nil {
		var large *http.MaxBytesError
		if errors.As(err, &large) {
			return err
		}
		return value.ErrInvalid
	}
	if err = decoder.Decode(new(any)); err != io.EOF {
		var large *http.MaxBytesError
		if errors.As(err, &large) {
			return err
		}
		return value.ErrInvalid
	}
	return nil
}

type responseWriter struct {
	http.ResponseWriter
	status int
}

func (w *responseWriter) WriteHeader(status int) {
	if w.status == 0 {
		w.status = status
		w.ResponseWriter.WriteHeader(status)
	}
}
func (w *responseWriter) Write(body []byte) (int, error) {
	if w.status == 0 {
		w.WriteHeader(200)
	}
	return w.ResponseWriter.Write(body)
}
func (w *responseWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func HTTP(handler http.Handler, metrics *Metrics) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id := r.Header.Get("X-Request-ID")
		if _, err := value.ParseKey(id); err != nil {
			id = value.NewID().String()
		}
		ctx, cancel := context.WithTimeout(context.WithValue(r.Context(), requestKey{}, id), 10*time.Second)
		defer cancel()
		r = r.WithContext(ctx)
		w.Header().Set("X-Request-ID", id)
		w.Header().Set("X-Content-Type-Options", "nosniff")
		start := time.Now()
		response := &responseWriter{ResponseWriter: w}
		handler.ServeHTTP(response, r)
		if response.status == 0 {
			response.status = 200
		}
		if r.URL.Path == "/healthz" || r.URL.Path == "/readyz" || r.URL.Path == "/metrics" {
			return
		}
		// Сырые пути с ID не используются как метки метрик.
		route := r.Pattern
		if route == "" {
			route = "unmatched"
		}
		metrics.Observe(r.Method, route, response.status, time.Since(start))
		slog.InfoContext(ctx, "http request", "request_id", id, "method", r.Method, "path", strings.TrimSpace(r.URL.Path), "status", response.status, "duration_ms", time.Since(start).Milliseconds())
	})
}
