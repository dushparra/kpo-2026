package analyze

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"time"

	"github.com/dushparra/kpo-2026/hw3/internal/bootstrap"
	"github.com/dushparra/kpo-2026/hw3/internal/disk"
	"github.com/dushparra/kpo-2026/hw3/internal/httpx"
	"github.com/dushparra/kpo-2026/hw3/internal/protocol"
)

type storeClient struct{ http httpx.Client }

func (c storeClient) Get(ctx context.Context, id protocol.SubmissionID) ([]byte, error) {
	return c.http.Do(ctx, http.MethodGet, "/artifacts/"+id.String(), "", nil, protocol.MaxArtifactBytes)
}

type handler struct{ service service }

func New(dataDir, storeURL string) (http.Handler, error) {
	return bootstrap.Handler(
		func() (reportRepository, error) {
			files, err := disk.Open(dataDir)
			return fileReports{dir: files}, err
		},
		func() (artifacts, error) {
			client, err := httpx.NewClient(storeURL, 3*time.Second)
			return storeClient{client}, err
		},
		newService,
		newHandler,
	)
}

func newHandler(s service) http.Handler {
	h := handler{service: s}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", httpx.Health)
	mux.HandleFunc("GET /assignments/{assignment}/reports", h.list)
	mux.HandleFunc("GET /assignments/{assignment}/reports/{id}", h.get)
	mux.HandleFunc("PUT /assignments/{assignment}/reports/{id}", h.put)
	return httpx.WithRequestLog(mux)
}

func assignmentID(w http.ResponseWriter, r *http.Request) (protocol.AssignmentID, bool) {
	assignment, err := protocol.ParseAssignmentID(r.PathValue("assignment"))
	if err != nil {
		httpx.WriteProblem(w, r, http.StatusBadRequest, "invalid_assignment_id", "Некорректный идентификатор задания", "")
		return assignment, false
	}
	return assignment, true
}

func reportIDs(w http.ResponseWriter, r *http.Request) (protocol.AssignmentID, protocol.SubmissionID, bool) {
	assignment, ok := assignmentID(w, r)
	if !ok {
		return assignment, protocol.SubmissionID{}, false
	}
	id, err := protocol.ParseSubmissionID(r.PathValue("id"))
	if err != nil {
		httpx.WriteProblem(w, r, http.StatusBadRequest, "invalid_submission_id", "Некорректный идентификатор сдачи", "")
		return assignment, id, false
	}
	return assignment, id, true
}

func (h handler) list(w http.ResponseWriter, r *http.Request) {
	assignment, ok := assignmentID(w, r)
	if !ok {
		return
	}
	reports, err := h.service.list(assignment)
	if err != nil {
		httpx.InternalError(w, r, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, reports)
}

func (h handler) get(w http.ResponseWriter, r *http.Request) {
	assignment, id, ok := reportIDs(w, r)
	if !ok {
		return
	}
	report, err := h.service.get(assignment, id)
	if errors.Is(err, errReportNotFound) {
		httpx.WriteProblem(w, r, http.StatusNotFound, "report_not_found", "Отчёт пока отсутствует", id.String())
		return
	}
	if err != nil {
		httpx.InternalError(w, r, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, report)
}

func (h handler) put(w http.ResponseWriter, r *http.Request) {
	assignment, id, ok := reportIDs(w, r)
	if !ok {
		return
	}
	var input protocol.AnalysisRequest
	if err := httpx.ReadJSON(w, r, &input); err != nil || len(input.Filename) == 0 || len(input.Filename) > 255 {
		httpx.WriteProblem(w, r, http.StatusBadRequest, "invalid_analysis", "Требуется имя файла", id.String())
		return
	}
	report, created, err := h.service.analyze(r.Context(), assignment, id, input.Filename)
	if err != nil {
		var upstream *artifactError
		if !errors.As(err, &upstream) {
			httpx.InternalError(w, r, err)
			return
		}
		h.writeArtifactError(w, r, id, upstream.err)
		return
	}
	status := http.StatusOK
	if created {
		status = http.StatusCreated
	}
	httpx.WriteJSON(w, status, report)
}

func (h handler) writeArtifactError(w http.ResponseWriter, r *http.Request, id protocol.SubmissionID, err error) {
	slog.WarnContext(r.Context(), "artifact fetch failed", "request_id", httpx.RequestID(r.Context()), "submission_id", id.String(), "error", err)
	var networkError net.Error
	switch {
	case httpx.HasStatus(err, http.StatusNotFound):
		httpx.WriteProblem(w, r, http.StatusConflict, "artifact_missing", "Артефакт ещё не сохранён", id.String())
	case httpx.HasStatus(err, http.StatusGatewayTimeout) || errors.As(err, &networkError) && networkError.Timeout():
		httpx.WriteProblem(w, r, http.StatusGatewayTimeout, "store_timeout", "Store не ответил вовремя", id.String())
	default:
		httpx.WriteProblem(w, r, http.StatusServiceUnavailable, "store_unavailable", "Analyze не смог получить артефакт из Store", id.String())
	}
}
