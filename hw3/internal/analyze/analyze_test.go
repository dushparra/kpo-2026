package analyze

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/dushparra/kpo-2026/hw3/internal/disk"
	"github.com/dushparra/kpo-2026/hw3/internal/httpx"
	"github.com/dushparra/kpo-2026/hw3/internal/protocol"
)

func TestAnalyzeReportsArtifactFailureAndCanRetry(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		name, code string
		storeErr   error
		want       int
	}{
		{"missing", "artifact_missing", &httpx.StatusError{Status: http.StatusNotFound}, http.StatusConflict},
		{"unavailable", "store_unavailable", &httpx.StatusError{Status: http.StatusServiceUnavailable}, http.StatusServiceUnavailable},
		{"timeout", "store_timeout", context.DeadlineExceeded, http.StatusGatewayTimeout},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			reports, err := disk.Open(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			source := &artifactStub{err: test.storeErr}
			h := handler{service: newService(fileReports{dir: reports}, source)}
			id := protocol.NewSubmissionID()
			response := performPut(h, id)
			var problem httpx.Problem
			if err := json.Unmarshal(response.Body.Bytes(), &problem); err != nil {
				t.Fatal(err)
			}
			if response.Code != test.want || problem.Code != test.code || problem.SubmissionID != id.String() {
				t.Fatalf("status = %d, problem = %+v", response.Code, problem)
			}

			source.err = nil
			created := performPut(h, id)
			if created.Code != http.StatusCreated {
				t.Fatalf("retry failed: %d %s", created.Code, created.Body)
			}
			var report protocol.Report
			if err := json.Unmarshal(created.Body.Bytes(), &report); err != nil || !report.Successful {
				t.Fatalf("expected a successful report: %+v, %v", report, err)
			}
			source.err = test.storeErr
			replayed := performPut(h, id)
			if replayed.Code != http.StatusOK || replayed.Body.String() != created.Body.String() || source.calls != 2 {
				t.Fatalf("cached report was lost after dependency failure: %d %s (calls %d)", replayed.Code, replayed.Body, source.calls)
			}
		})
	}
}

type artifactStub struct {
	err   error
	calls int
}

func (s *artifactStub) Get(_ context.Context, _ protocol.SubmissionID) ([]byte, error) {
	s.calls++
	return []byte("package main\nfunc main() {}"), s.err
}

func performPut(handler handler, id protocol.SubmissionID) *httptest.ResponseRecorder {
	input := httptest.NewRequest(http.MethodPut, "/", strings.NewReader(`{"filename":"main.go"}`))
	input.SetPathValue("assignment", "hw3")
	input.SetPathValue("id", id.String())
	response := httptest.NewRecorder()
	httpx.WithRequestLog(http.HandlerFunc(handler.put)).ServeHTTP(response, input)
	return response
}
