package gateway

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"

	"github.com/dushparra/kpo-2026/hw3/internal/httpx"
	"github.com/dushparra/kpo-2026/hw3/internal/protocol"
)

type artifactClient struct{ http httpx.Client }

func (c artifactClient) Put(ctx context.Context, id protocol.SubmissionID, payload []byte) error {
	_, err := c.http.Do(ctx, http.MethodPut, "/artifacts/"+id.String(), "application/octet-stream", bytes.NewReader(payload), 0)
	return err
}

type analysisClient struct{ http httpx.Client }

func reportsPath(assignment protocol.AssignmentID) string {
	return "/assignments/" + assignment.String() + "/reports"
}

func (c analysisClient) Start(ctx context.Context, assignment protocol.AssignmentID, id protocol.SubmissionID, filename string) (protocol.Report, error) {
	body, err := json.Marshal(protocol.AnalysisRequest{Filename: filename})
	if err != nil {
		return protocol.Report{}, err
	}
	data, err := c.http.Do(ctx, http.MethodPut, reportsPath(assignment)+"/"+id.String(), "application/json", bytes.NewReader(body), httpx.MaxJSONResponse)
	if err != nil {
		return protocol.Report{}, err
	}
	return decodeReport(data, assignment, id)
}

func (c analysisClient) Get(ctx context.Context, assignment protocol.AssignmentID, id protocol.SubmissionID) (*protocol.Report, error) {
	data, err := c.http.Do(ctx, http.MethodGet, reportsPath(assignment)+"/"+id.String(), "", nil, httpx.MaxJSONResponse)
	if httpx.HasStatus(err, http.StatusNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	report, err := decodeReport(data, assignment, id)
	return &report, err
}

func (c analysisClient) List(ctx context.Context, assignment protocol.AssignmentID) ([]protocol.Report, error) {
	data, err := c.http.Do(ctx, http.MethodGet, reportsPath(assignment), "", nil, httpx.MaxJSONResponse)
	if err != nil {
		return nil, err
	}
	var reports []protocol.Report
	if err := json.Unmarshal(data, &reports); err != nil {
		return nil, err
	}
	seen := make(map[string]bool, len(reports))
	for _, report := range reports {
		if _, err := protocol.ParseSubmissionID(report.SubmissionID); err != nil {
			return nil, err
		}
		if report.AssignmentID != assignment.String() || seen[report.SubmissionID] || !validReport(report) {
			return nil, errors.New("unexpected report in assignment response")
		}
		seen[report.SubmissionID] = true
	}
	return reports, nil
}

func decodeReport(data []byte, assignment protocol.AssignmentID, id protocol.SubmissionID) (protocol.Report, error) {
	var report protocol.Report
	if err := json.Unmarshal(data, &report); err != nil {
		return protocol.Report{}, err
	}
	if report.AssignmentID != assignment.String() || report.SubmissionID != id.String() || !validReport(report) {
		return protocol.Report{}, errors.New("unexpected report in analysis response")
	}
	return report, nil
}

func validReport(report protocol.Report) bool {
	return !report.CheckedAt.IsZero() && len(report.Checks) > 0 &&
		report.Successful == report.AllChecksPassed()
}
