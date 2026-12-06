package gateway

import (
	"errors"
	"fmt"
	"io"
	"log/slog"
	"mime/multipart"
	"net"
	"net/http"
	"net/url"
	"path"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/dushparra/kpo-2026/hw3/api"
	"github.com/dushparra/kpo-2026/hw3/internal/bootstrap"
	"github.com/dushparra/kpo-2026/hw3/internal/disk"
	"github.com/dushparra/kpo-2026/hw3/internal/httpx"
	"github.com/dushparra/kpo-2026/hw3/internal/protocol"
)

type handler struct{ service service }

func New(dataDir, storeURL, analyzeURL string) (http.Handler, error) {
	return bootstrap.Handler(
		func() (submissionRepository, error) {
			files, err := disk.Open(dataDir)
			return fileSubmissions{dir: files}, err
		},
		func() (artifactWriter, error) {
			client, err := httpx.NewClient(storeURL, 4*time.Second)
			return artifactClient{http: client}, err
		},
		func() (analysisService, error) {
			client, err := httpx.NewClient(analyzeURL, 7*time.Second)
			return analysisClient{http: client}, err
		},
		newService,
		newHandler,
	)
}

func newHandler(s service) http.Handler {
	h := handler{service: s}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", httpx.Health)
	mux.HandleFunc("GET /openapi.yaml", api.Serve)
	mux.HandleFunc("POST /submissions", h.submit)
	mux.HandleFunc("GET /submissions/{id}", h.get)
	mux.HandleFunc("GET /assignments/{assignment}/reports", h.summary)
	mux.HandleFunc("GET /{$}", h.dashboard)
	return httpx.WithRequestLog(mux)
}

type inputError struct {
	status  int
	code    string
	message string
}

func (e *inputError) Error() string { return e.message }

func readUpload(w http.ResponseWriter, r *http.Request) (upload, error) {
	var input upload
	keys := r.Header.Values("Idempotency-Key")
	if len(keys) > 1 || len(keys) == 1 && !validKey(keys[0]) {
		return input, &inputError{http.StatusBadRequest, "invalid_idempotency_key", "Idempotency-Key должен содержать от 1 до 128 букв ASCII, цифр или символов ._-"}
	}
	if len(keys) == 1 {
		input.key = keys[0]
	}

	r.Body = http.MaxBytesReader(w, r.Body, protocol.MaxArtifactBytes+(64<<10))
	if err := r.ParseMultipartForm(1 << 20); err != nil {
		return input, uploadReadError(err)
	}
	form := r.MultipartForm
	defer form.RemoveAll()
	students, assignments, files := form.Value["student_id"], form.Value["assignment_id"], form.File["file"]
	if len(form.Value) != 2 || len(form.File) != 1 || len(students) != 1 || len(assignments) != 1 || len(files) != 1 {
		return input, &inputError{http.StatusBadRequest, "invalid_upload", "Нужны ровно три поля multipart: student_id, assignment_id и file"}
	}
	var err error
	if input.student, err = parseStudentID(students[0]); err != nil {
		return input, &inputError{http.StatusBadRequest, "invalid_student_id", "ID студента должен быть положительным целым числом uint64"}
	}
	if input.assignment, err = protocol.ParseAssignmentID(strings.TrimSpace(assignments[0])); err != nil {
		return input, &inputError{http.StatusBadRequest, "invalid_assignment_id", "ID задания должен начинаться с буквы ASCII или цифры и содержать до 64 символов A–Z, a–z, 0–9, _ и -"}
	}
	input.filename = strings.TrimSpace(path.Base(strings.ReplaceAll(files[0].Filename, "\\", "/")))
	if input.filename == "." || input.filename == ".." || input.filename == "/" ||
		input.filename == "" || len(input.filename) > 255 || !utf8.ValidString(input.filename) ||
		strings.ContainsFunc(input.filename, unicode.IsControl) {
		return input, &inputError{http.StatusBadRequest, "invalid_filename", "Некорректное имя файла"}
	}
	if files[0].Size > protocol.MaxArtifactBytes {
		return input, &inputError{http.StatusRequestEntityTooLarge, "artifact_too_large", "Файл превышает 8 МиБ"}
	}
	file, err := files[0].Open()
	if err != nil {
		return input, fmt.Errorf("open uploaded file: %w", err)
	}
	defer file.Close()
	input.payload, err = io.ReadAll(file)
	return input, err
}

func validKey(value string) bool {
	if len(value) == 0 || len(value) > 128 {
		return false
	}
	for _, ch := range value {
		if !(ch >= 'a' && ch <= 'z' || ch >= 'A' && ch <= 'Z' || ch >= '0' && ch <= '9' ||
			ch == '.' || ch == '_' || ch == '-') {
			return false
		}
	}
	return true
}

func uploadReadError(err error) error {
	var tooLarge *http.MaxBytesError
	if errors.As(err, &tooLarge) || errors.Is(err, multipart.ErrMessageTooLarge) {
		return &inputError{http.StatusRequestEntityTooLarge, "artifact_too_large", "Размер запроса превышает допустимый предел"}
	}
	return &inputError{http.StatusBadRequest, "invalid_upload", "Не удалось прочитать multipart/form-data"}
}

func (h handler) submit(w http.ResponseWriter, r *http.Request) {
	input, err := readUpload(w, r)
	if err != nil {
		var invalid *inputError
		if errors.As(err, &invalid) {
			httpx.WriteProblem(w, r, invalid.status, invalid.code, invalid.message, "")
		} else {
			httpx.InternalError(w, r, err)
		}
		return
	}

	result, created, err := h.service.submit(r.Context(), input)
	if err != nil {
		writeServiceError(w, r, err, result.ID)
		return
	}
	w.Header().Set("Location", "/submissions/"+result.ID)
	status := http.StatusOK
	if created {
		status = http.StatusCreated
	}
	httpx.WriteJSON(w, status, result)
}

func (h handler) get(w http.ResponseWriter, r *http.Request) {
	id, err := protocol.ParseSubmissionID(r.PathValue("id"))
	if err != nil {
		httpx.WriteProblem(w, r, http.StatusBadRequest, "invalid_submission_id", "Некорректный идентификатор сдачи", "")
		return
	}
	result, err := h.service.get(r.Context(), id)
	if err != nil {
		writeServiceError(w, r, err, id.String())
		return
	}
	httpx.WriteJSON(w, http.StatusOK, result)
}

func (h handler) summary(w http.ResponseWriter, r *http.Request) {
	assignment, err := protocol.ParseAssignmentID(r.PathValue("assignment"))
	if err != nil {
		httpx.WriteProblem(w, r, http.StatusBadRequest, "invalid_assignment_id", "Некорректный идентификатор задания", "")
		return
	}
	result, err := h.service.summary(r.Context(), assignment)
	if err != nil {
		writeServiceError(w, r, err, "")
		return
	}
	httpx.WriteJSON(w, http.StatusOK, result)
}

func writeServiceError(w http.ResponseWriter, r *http.Request, err error, id string) {
	var downstream *downstreamError
	switch {
	case errors.Is(err, errKeyConflict):
		httpx.WriteProblem(w, r, http.StatusConflict, "idempotency_conflict", "Этот Idempotency-Key уже использован с другими данными", "")
	case errors.Is(err, errUnknownSubmission):
		httpx.WriteProblem(w, r, http.StatusNotFound, "submission_not_found", "Сдача не найдена", id)
	case errors.As(err, &downstream):
		slog.WarnContext(r.Context(), "upstream request failed", "request_id", httpx.RequestID(r.Context()), "submission_id", id, "error", err)
		status, code, message := upstreamProblem(downstream)
		httpx.WriteProblem(w, r, status, code, message, id)
	default:
		httpx.InternalError(w, r, err)
	}
}

func upstreamProblem(err *downstreamError) (int, string, string) {
	var timeout net.Error
	var connection *url.Error
	var upstream *httpx.StatusError
	component := err.component
	if component == "analyze" && errors.As(err, &upstream) {
		switch {
		case upstream.Status == http.StatusGatewayTimeout && upstream.Code == "store_timeout",
			upstream.Status == http.StatusServiceUnavailable && upstream.Code == "store_unavailable":
			component = "store"
		}
	}
	name := "Store"
	if component == "analyze" {
		name = "Analyze"
	}
	switch {
	case httpx.HasStatus(err, http.StatusGatewayTimeout) || errors.As(err, &timeout) && timeout.Timeout():
		return http.StatusGatewayTimeout, component + "_timeout", name + " не ответил вовремя"
	case httpx.HasStatus(err, http.StatusServiceUnavailable) || errors.As(err, &connection):
		return http.StatusServiceUnavailable, component + "_unavailable", name + " временно недоступен или не может завершить запрос"
	default:
		return http.StatusBadGateway, component + "_error", name + " вернул ошибку при обработке запроса"
	}
}
