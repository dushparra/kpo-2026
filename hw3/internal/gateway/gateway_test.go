package gateway

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/dushparra/kpo-2026/hw3/internal/analyze"
	"github.com/dushparra/kpo-2026/hw3/internal/httpx"
	"github.com/dushparra/kpo-2026/hw3/internal/protocol"
	"github.com/dushparra/kpo-2026/hw3/internal/store"
)

const goMain = "package main\nfunc main() {}\n"

func TestSubmissionReportAndAssignmentDashboard(t *testing.T) {
	t.Parallel()
	stack := newStack(t, t.TempDir())
	green := submit(t, stack.gateway, "00027", "hw3", "main<report>.go", goMain, "first")
	wantCode(t, green, http.StatusCreated)
	accepted := decode[submissionView](t, green)
	if accepted.Status != passed || accepted.StudentID != "27" || accepted.Report == nil || !accepted.Report.Successful {
		t.Fatalf("successful submission: %+v", accepted)
	}
	if want := "/submissions/" + accepted.ID; green.Header().Get("Location") != want {
		t.Fatalf("Location = %q, want %q", green.Header().Get("Location"), want)
	}
	if stack.store.lastRequest.Load() != "test-request" || stack.analyze.lastRequest.Load() != "test-request" {
		t.Fatal("the request ID was not forwarded across both HTTP boundaries")
	}

	rejectedResponse := submit(t, stack.gateway, "18446744073709551615", "hw3", "README.md", "# Homework", "second")
	wantCode(t, rejectedResponse, http.StatusCreated)
	rejected := decode[submissionView](t, rejectedResponse)
	if rejected.Status != failed || rejected.Report == nil || rejected.Report.Successful {
		t.Fatalf("failed build was not saved as a report: %+v", rejected)
	}
	other := submit(t, stack.gateway, "27", "hw4", "main.go", goMain, "third")
	wantCode(t, other, http.StatusCreated)

	detail := request(stack.gateway, http.MethodGet, green.Header().Get("Location"))
	wantCode(t, detail, http.StatusOK)
	saved := decode[submissionView](t, detail)
	if saved.ID != accepted.ID || !saved.Report.CheckedAt.Equal(accepted.Report.CheckedAt) {
		t.Fatalf("the saved result differs from the upload response: %+v", saved)
	}

	summary := getSummary(t, stack.gateway, "hw3")
	if summary.Counts != (counts{Total: 2, Passed: 1, Failed: 1}) || len(summary.Submissions) != 2 ||
		summary.Submissions[0].ID != rejected.ID || summary.Submissions[1].ID != accepted.ID {
		t.Fatalf("incorrect assignment summary: %+v", summary)
	}
	empty := getSummary(t, stack.gateway, "unknown")
	if empty.Submissions == nil || len(empty.Submissions) != 0 || empty.Counts.Total != 0 {
		t.Fatalf("empty assignment must return an empty JSON array: %+v", empty)
	}

	dashboard := request(stack.gateway, http.MethodGet, "/?assignment_id=hw3")
	wantCode(t, dashboard, http.StatusOK)
	for _, fragment := range []string{"main&lt;report&gt;.go", "class=\"status passed\"", "class=\"status failed\"", "Детали проверки"} {
		if !strings.Contains(dashboard.Body.String(), fragment) {
			t.Errorf("dashboard is missing %q", fragment)
		}
	}
	spec := request(stack.gateway, http.MethodGet, "/openapi.yaml")
	wantCode(t, spec, http.StatusOK)
	if !strings.Contains(spec.Body.String(), "openapi: 3.0.3") || !strings.Contains(spec.Header().Get("Content-Type"), "yaml") {
		t.Fatal("OpenAPI document was not served")
	}
}

func TestSameKeyRecoversAfterStoreAndAnalyzeFailures(t *testing.T) {
	t.Parallel()
	stack := newStack(t, t.TempDir())
	stack.store.status.Store(http.StatusServiceUnavailable)

	unavailable := submit(t, stack.gateway, "1", "hw3", "main.go", goMain, "retry-key")
	storeError := wantProblem(t, unavailable, http.StatusServiceUnavailable, "store_unavailable")
	if storeError.SubmissionID == "" || stack.analyze.calls.Load() != 0 {
		t.Fatalf("invalid partial result or analysis started too soon: %+v", storeError)
	}
	pendingDetail := request(stack.gateway, http.MethodGet, "/submissions/"+storeError.SubmissionID)
	wantCode(t, pendingDetail, http.StatusOK)
	if result := decode[submissionView](t, pendingDetail); result.Status != pending || result.Report != nil {
		t.Fatalf("partial submission has a report: %+v", result)
	}
	if summary := getSummary(t, stack.gateway, "hw3"); summary.Counts != (counts{Total: 1, Pending: 1}) {
		t.Fatalf("pending submission missing: %+v", summary)
	}

	// После восстановления Store тот же запрос сохраняет файл и доходит до Analyze.
	stack.store.status.Store(0)
	stack.analyze.status.Store(http.StatusServiceUnavailable)
	interrupted := submit(t, stack.gateway, "1", "hw3", "main.go", goMain, "retry-key")
	analyzeError := wantProblem(t, interrupted, http.StatusServiceUnavailable, "analyze_unavailable")
	if analyzeError.SubmissionID != storeError.SubmissionID {
		t.Fatalf("retry created another submission: %+v", analyzeError)
	}
	artifact := request(stack.store, http.MethodGet, "/artifacts/"+storeError.SubmissionID)
	wantCode(t, artifact, http.StatusOK)
	if artifact.Body.String() != goMain {
		t.Fatal("the artifact was lost after Analyze became unavailable")
	}
	wantProblem(t, request(stack.gateway, http.MethodGet, "/assignments/hw3/reports"), http.StatusServiceUnavailable, "analyze_unavailable")
	dashboard := request(stack.gateway, http.MethodGet, "/?assignment_id=hw3")
	wantCode(t, dashboard, http.StatusServiceUnavailable)
	if !strings.Contains(dashboard.Body.String(), "role=\"alert\"") {
		t.Fatal("the dashboard did not show the upstream failure")
	}

	stack.analyze.status.Store(0)
	recovered := submit(t, stack.gateway, "1", "hw3", "main.go", goMain, "retry-key")
	wantCode(t, recovered, http.StatusOK)
	result := decode[submissionView](t, recovered)
	if result.ID != storeError.SubmissionID || result.Status != passed || result.Report == nil {
		t.Fatalf("recovery returned %+v", result)
	}
	for _, change := range []struct{ student, assignment, name, content string }{
		{"2", "hw3", "main.go", goMain},
		{"1", "hw4", "main.go", goMain},
		{"1", "hw3", "new.go", goMain},
		{"1", "hw3", "main.go", "package main"},
	} {
		conflict := submit(t, stack.gateway, change.student, change.assignment, change.name, change.content, "retry-key")
		wantProblem(t, conflict, http.StatusConflict, "idempotency_conflict")
	}
	if summary := getSummary(t, stack.gateway, "hw3"); summary.Counts != (counts{Total: 1, Passed: 1}) {
		t.Fatalf("recovery created duplicate submissions: %+v", summary)
	}
}

func TestStoreFailureDuringAnalysisIdentifiesStoreAndPreservesSubmission(t *testing.T) {
	t.Parallel()
	stack := newStack(t, t.TempDir())
	stack.store.getStatus.Store(http.StatusServiceUnavailable)
	response := submit(t, stack.gateway, "1", "hw3", "main.go", goMain, "read-retry")
	failure := wantProblem(t, response, http.StatusServiceUnavailable, "store_unavailable")
	if failure.SubmissionID == "" || stack.analyze.calls.Load() == 0 {
		t.Fatalf("expected a stored submission and an attempted analysis: %+v", failure)
	}
	detail := request(stack.gateway, http.MethodGet, "/submissions/"+failure.SubmissionID)
	wantCode(t, detail, http.StatusOK)
	if result := decode[submissionView](t, detail); result.Status != pending || result.Report != nil {
		t.Fatalf("expected a pending submission: %+v", result)
	}

	stack.store.getStatus.Store(0)
	artifact := request(stack.store, http.MethodGet, "/artifacts/"+failure.SubmissionID)
	wantCode(t, artifact, http.StatusOK)
	if artifact.Body.String() != goMain {
		t.Fatalf("unexpected stored artifact: %q", artifact.Body.String())
	}
	response = submit(t, stack.gateway, "1", "hw3", "main.go", goMain, "read-retry")
	wantCode(t, response, http.StatusOK)
	if result := decode[submissionView](t, response); result.ID != failure.SubmissionID || result.Status != passed {
		t.Fatalf("retry returned %+v", result)
	}
}

func TestConcurrentReplayCreatesOneSubmissionAndOneReport(t *testing.T) {
	t.Parallel()
	stack := newStack(t, t.TempDir())
	const requests = 6

	inputs := make([]*http.Request, requests)
	for i := range inputs {
		inputs[i] = uploadRequest(t, "1", "hw3", "main.go", goMain, "same")
	}
	responses := make(chan *httptest.ResponseRecorder, requests)
	var work sync.WaitGroup
	for _, input := range inputs {
		work.Go(func() {
			response := httptest.NewRecorder()
			stack.gateway.ServeHTTP(response, input)
			responses <- response
		})
	}
	work.Wait()
	close(responses)

	var first submissionView
	var created int
	for response := range responses {
		if response.Code == http.StatusCreated {
			created++
		} else {
			wantCode(t, response, http.StatusOK)
		}
		result := decode[submissionView](t, response)
		if result.Status != passed || result.Report == nil {
			t.Fatalf("unexpected result: %+v", result)
		}
		if first.ID == "" {
			first = result
		}
		if result.ID != first.ID || !result.SubmittedAt.Equal(first.SubmittedAt) ||
			!result.Report.CheckedAt.Equal(first.Report.CheckedAt) {
			t.Fatalf("parallel retries diverged: first=%+v result=%+v", first, result)
		}
	}
	if created != 1 {
		t.Fatalf("number of creations = %d, want 1", created)
	}
	if summary := getSummary(t, stack.gateway, "hw3"); summary.Counts != (counts{Total: 1, Passed: 1}) {
		t.Fatalf("parallel replays produced duplicates: %+v", summary)
	}
}

func TestSubmissionAndReportSurviveServiceRestart(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	stack := newStack(t, dir)
	created := submit(t, stack.gateway, "1", "hw3", "main.go", goMain, "")
	wantCode(t, created, http.StatusCreated)
	before := decode[submissionView](t, created)

	stack = newStack(t, dir)
	detail := request(stack.gateway, http.MethodGet, "/submissions/"+before.ID)
	wantCode(t, detail, http.StatusOK)
	after := decode[submissionView](t, detail)
	if before.ID != after.ID || !before.SubmittedAt.Equal(after.SubmittedAt) ||
		after.Report == nil || !before.Report.CheckedAt.Equal(after.Report.CheckedAt) {
		t.Fatalf("data changed after restart: before=%+v after=%+v", before, after)
	}
	persisted := request(stack.store, http.MethodGet, "/artifacts/"+before.ID)
	wantCode(t, persisted, http.StatusOK)
	if persisted.Body.String() != goMain {
		t.Fatal("artifact bytes changed after restart")
	}
}

func TestGatewayRejectsBadInputBeforeContactingServices(t *testing.T) {
	t.Parallel()
	stack := newStack(t, t.TempDir())
	tests := []struct {
		student, assignment, filename, contents, key, code string
		status                                             int
	}{
		{"0", "hw3", "main.go", goMain, "", "invalid_student_id", 400},
		{"-1", "hw3", "main.go", goMain, "", "invalid_student_id", 400},
		{"18446744073709551616", "hw3", "main.go", goMain, "", "invalid_student_id", 400},
		{"1", "../hw3", "main.go", goMain, "", "invalid_assignment_id", 400},
		{"1", "hw3", "..", goMain, "", "invalid_filename", 400},
		{"1", "hw3", "main.go", goMain, "bad key", "invalid_idempotency_key", 400},
		{"1", "hw3", "main.go", strings.Repeat("a", protocol.MaxArtifactBytes+1), "", "artifact_too_large", 413},
	}
	for _, test := range tests {
		t.Run(test.code+"/"+test.student, func(t *testing.T) {
			t.Parallel()
			response := submit(t, stack.gateway, test.student, test.assignment, test.filename, test.contents, test.key)
			wantProblem(t, response, test.status, test.code)
		})
	}
	t.Cleanup(func() {
		if stack.store.calls.Load() != 0 || stack.analyze.calls.Load() != 0 {
			t.Error("invalid requests reached a backend")
		}
	})
	wantProblem(t, request(stack.gateway, http.MethodPost, "/submissions"), http.StatusBadRequest, "invalid_upload")
	wantProblem(t, request(stack.gateway, http.MethodGet, "/submissions/bad"), http.StatusBadRequest, "invalid_submission_id")
	wantProblem(t, request(stack.gateway, http.MethodGet, "/submissions/"+protocol.NewSubmissionID().String()), http.StatusNotFound, "submission_not_found")
	wantProblem(t, request(stack.gateway, http.MethodGet, "/assignments/%2e%2e%2fhw3/reports"), http.StatusBadRequest, "invalid_assignment_id")
}

func TestUpstreamFailureCodes(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		service, code string
		failure       error
		status        int
	}{
		{"store", "store_timeout", &url.Error{Err: timeoutError{}}, http.StatusGatewayTimeout},
		{"analyze", "analyze_timeout", &httpx.StatusError{Status: 504}, http.StatusGatewayTimeout},
		{"analyze", "store_timeout", &httpx.StatusError{Status: 504, Code: "store_timeout"}, http.StatusGatewayTimeout},
		{"store", "store_unavailable", &url.Error{Err: errors.New("connection refused")}, http.StatusServiceUnavailable},
		{"analyze", "analyze_unavailable", &httpx.StatusError{Status: 503}, http.StatusServiceUnavailable},
		{"analyze", "analyze_error", &httpx.StatusError{Status: 500}, http.StatusBadGateway},
		{"analyze", "analyze_error", errors.New("malformed response"), http.StatusBadGateway},
	} {
		t.Run(test.code, func(t *testing.T) {
			t.Parallel()
			status, code, message := upstreamProblem(&downstreamError{test.service, test.failure})
			if status != test.status || code != test.code || message == "" {
				t.Fatalf("status=%d, code=%q, message=%q", status, code, message)
			}
		})
	}
}

func TestGatewayRejectsInconsistentAnalysisReport(t *testing.T) {
	t.Parallel()
	storeServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusCreated)
	}))
	t.Cleanup(storeServer.Close)

	const key = "inconsistent-report"
	id := protocol.SubmissionIDForKey(key).String()
	analyzeServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		httpx.WriteJSON(w, http.StatusCreated, protocol.Report{
			SubmissionID: id,
			AssignmentID: "hw3",
			Successful:   true,
			CheckedAt:    time.Unix(1, 0).UTC(),
			Checks:       []protocol.Check{{Name: "go_source", Passed: false, Detail: "Ошибка синтаксиса"}},
		})
	}))
	t.Cleanup(analyzeServer.Close)

	handler, err := New(t.TempDir(), storeServer.URL, analyzeServer.URL)
	if err != nil {
		t.Fatal(err)
	}
	response := submit(t, handler, "1", "hw3", "main.go", goMain, key)
	problem := wantProblem(t, response, http.StatusBadGateway, "analyze_error")
	if problem.SubmissionID != id {
		t.Fatalf("submission ID = %q, want %q", problem.SubmissionID, id)
	}
}

type timeoutError struct{}

func (timeoutError) Error() string   { return "timeout" }
func (timeoutError) Timeout() bool   { return true }
func (timeoutError) Temporary() bool { return true }

type backend struct {
	handler     http.Handler
	status      atomic.Int32
	getStatus   atomic.Int32
	calls       atomic.Int32
	lastRequest atomic.Value
}

func (b *backend) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	b.calls.Add(1)
	b.lastRequest.Store(r.Header.Get("X-Request-ID"))
	status := b.status.Load()
	if status == 0 && r.Method == http.MethodGet {
		status = b.getStatus.Load()
	}
	if status != 0 {
		http.Error(w, "test outage", int(status))
		return
	}
	b.handler.ServeHTTP(w, r)
}

type testStack struct {
	store, analyze *backend
	gateway        http.Handler
}

func newStack(t *testing.T, dir string) testStack {
	t.Helper()
	storeHandler, err := store.New(filepath.Join(dir, "store"))
	if err != nil {
		t.Fatal(err)
	}
	storeBackend := &backend{handler: storeHandler}
	storeServer := httptest.NewServer(storeBackend)
	t.Cleanup(storeServer.Close)

	analyzeHandler, err := analyze.New(filepath.Join(dir, "analyze"), storeServer.URL)
	if err != nil {
		t.Fatal(err)
	}
	analyzeBackend := &backend{handler: analyzeHandler}
	analyzeServer := httptest.NewServer(analyzeBackend)
	t.Cleanup(analyzeServer.Close)

	gatewayHandler, err := New(filepath.Join(dir, "gateway"), storeServer.URL, analyzeServer.URL)
	if err != nil {
		t.Fatal(err)
	}
	return testStack{storeBackend, analyzeBackend, gatewayHandler}
}

func request(handler http.Handler, method, endpoint string) *httptest.ResponseRecorder {
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, httptest.NewRequest(method, endpoint, nil))
	return response
}

func submit(t *testing.T, endpoint http.Handler, student, assignment, name, content, key string) *httptest.ResponseRecorder {
	t.Helper()
	response := httptest.NewRecorder()
	endpoint.ServeHTTP(response, uploadRequest(t, student, assignment, name, content, key))
	return response
}

func uploadRequest(t *testing.T, student, assignment, name, content, key string) *http.Request {
	t.Helper()
	var body bytes.Buffer
	form := multipart.NewWriter(&body)
	if err := form.WriteField("student_id", student); err != nil {
		t.Fatal(err)
	}
	if err := form.WriteField("assignment_id", assignment); err != nil {
		t.Fatal(err)
	}
	file, err := form.CreateFormFile("file", name)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := io.WriteString(file, content); err != nil {
		t.Fatal(err)
	}
	if err := form.Close(); err != nil {
		t.Fatal(err)
	}
	input := httptest.NewRequest(http.MethodPost, "/submissions", &body)
	input.Header.Set("Content-Type", form.FormDataContentType())
	input.Header.Set("X-Request-ID", "test-request")
	if key != "" {
		input.Header.Set("Idempotency-Key", key)
	}
	return input
}

func getSummary(t *testing.T, handler http.Handler, assignment string) assignmentView {
	t.Helper()
	response := request(handler, http.MethodGet, "/assignments/"+assignment+"/reports")
	wantCode(t, response, http.StatusOK)
	return decode[assignmentView](t, response)
}

func wantProblem(t *testing.T, response *httptest.ResponseRecorder, status int, code string) httpx.Problem {
	t.Helper()
	wantCode(t, response, status)
	problem := decode[httpx.Problem](t, response)
	if problem.Code != code || problem.Message == "" || problem.RequestID == "" ||
		problem.RequestID != response.Header().Get("X-Request-ID") {
		t.Fatalf("unexpected error response: %+v", problem)
	}
	return problem
}

func decode[T any](t *testing.T, response *httptest.ResponseRecorder) T {
	t.Helper()
	var value T
	if err := json.Unmarshal(response.Body.Bytes(), &value); err != nil {
		t.Fatalf("cannot decode %s: %v", response.Body.String(), err)
	}
	return value
}

func wantCode(t *testing.T, response *httptest.ResponseRecorder, status int) {
	t.Helper()
	if response.Code != status {
		t.Fatalf("status = %d, want %d. Response: %s", response.Code, status, response.Body.String())
	}
}
