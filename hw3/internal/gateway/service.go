package gateway

import (
	"context"
	"sort"

	"github.com/dushparra/kpo-2026/hw3/internal/protocol"
)

type artifactWriter interface {
	Put(context.Context, protocol.SubmissionID, []byte) error
}

type analysisService interface {
	Start(context.Context, protocol.AssignmentID, protocol.SubmissionID, string) (protocol.Report, error)
	// Get возвращает копию отчёта или nil, пока отчёта нет.
	Get(context.Context, protocol.AssignmentID, protocol.SubmissionID) (*protocol.Report, error)
	List(context.Context, protocol.AssignmentID) ([]protocol.Report, error)
}

type submissionRepository interface {
	// create возвращает false без ошибки, если запись с таким ID уже есть.
	create(record) (bool, error)
	// get возвращает независимое значение или errUnknownSubmission.
	get(protocol.SubmissionID) (record, error)
	// list возвращает независимые копии записей.
	list() ([]record, error)
}

type service struct {
	submissions submissionRepository
	artifacts   artifactWriter
	analysis    analysisService
}

func newService(submissions submissionRepository, artifacts artifactWriter, analysis analysisService) service {
	return service{submissions: submissions, artifacts: artifacts, analysis: analysis}
}

type downstreamError struct {
	component string
	err       error
}

func (e *downstreamError) Error() string { return e.component + ": " + e.err.Error() }
func (e *downstreamError) Unwrap() error { return e.err }

type status string

const (
	pending status = "pending"
	passed  status = "passed"
	failed  status = "failed"
)

type submissionView struct {
	submission
	Status status           `json:"status"`
	Report *protocol.Report `json:"report,omitempty"`
}

func viewOf(submission submission, report *protocol.Report) submissionView {
	state := pending
	if report != nil {
		state = failed
		if report.Successful {
			state = passed
		}
	}
	return submissionView{submission: submission, Status: state, Report: report}
}

type counts struct {
	Total   int `json:"total"`
	Passed  int `json:"passed"`
	Failed  int `json:"failed"`
	Pending int `json:"pending"`
}

type assignmentView struct {
	AssignmentID string           `json:"assignment_id"`
	Counts       counts           `json:"counts"`
	Submissions  []submissionView `json:"submissions"`
}

func (s service) submit(ctx context.Context, input upload) (submissionView, bool, error) {
	id := protocol.NewSubmissionID()
	if input.key != "" {
		id = protocol.SubmissionIDForKey(input.key)
	}
	// Регистрируем сдачу заранее, чтобы она появилась в сводке даже при сбое Store или Analyze.
	saved, created, err := s.register(id, input)
	if err != nil {
		return submissionView{}, false, err
	}
	if err := s.artifacts.Put(ctx, id, input.payload); err != nil {
		return viewOf(saved, nil), false, &downstreamError{"store", err}
	}
	report, err := s.analysis.Start(ctx, input.assignment, id, saved.Filename)
	if err != nil {
		return viewOf(saved, nil), false, &downstreamError{"analyze", err}
	}
	return viewOf(saved, &report), created, nil
}

func (s service) register(id protocol.SubmissionID, input upload) (submission, bool, error) {
	candidate := newRecord(id, input)
	created, err := s.submissions.create(candidate)
	if err != nil || created {
		return candidate.submission, created, err
	}
	saved, err := s.submissions.get(id)
	if err != nil {
		return submission{}, false, err
	}
	// Тот же ключ можно использовать повторно только для той же сдачи и того же файла.
	if !saved.matches(candidate) {
		return submission{}, false, errKeyConflict
	}
	return saved.submission, false, nil
}

func (s service) get(ctx context.Context, id protocol.SubmissionID) (submissionView, error) {
	saved, err := s.submissions.get(id)
	if err != nil {
		return submissionView{}, err
	}
	assignment, err := protocol.ParseAssignmentID(saved.Assignment)
	if err != nil {
		return submissionView{}, err
	}
	report, err := s.analysis.Get(ctx, assignment, id)
	if err != nil {
		return submissionView{}, &downstreamError{"analyze", err}
	}
	return viewOf(saved.submission, report), nil
}

func (s service) summary(ctx context.Context, assignment protocol.AssignmentID) (assignmentView, error) {
	result := assignmentView{AssignmentID: assignment.String(), Submissions: []submissionView{}}
	records, err := s.submissions.list()
	if err != nil {
		return assignmentView{}, err
	}
	// Сводка строится по списку сдач, поэтому в неё попадают и те, у которых пока нет отчёта.
	for _, record := range records {
		if record.Assignment == result.AssignmentID {
			result.Submissions = append(result.Submissions, viewOf(record.submission, nil))
		}
	}
	if len(result.Submissions) == 0 {
		return result, nil
	}

	reports, err := s.analysis.List(ctx, assignment)
	if err != nil {
		return assignmentView{}, &downstreamError{"analyze", err}
	}
	byID := make(map[string]*protocol.Report, len(reports))
	for i := range reports {
		byID[reports[i].SubmissionID] = &reports[i]
	}
	for i, row := range result.Submissions {
		row = viewOf(row.submission, byID[row.ID])
		result.Submissions[i] = row
		switch row.Status {
		case passed:
			result.Counts.Passed++
		case failed:
			result.Counts.Failed++
		case pending:
			result.Counts.Pending++
		}
	}
	result.Counts.Total = len(result.Submissions)
	sort.Slice(result.Submissions, func(i, j int) bool {
		left, right := result.Submissions[i], result.Submissions[j]
		if left.SubmittedAt.Equal(right.SubmittedAt) {
			return left.ID < right.ID
		}
		return left.SubmittedAt.After(right.SubmittedAt)
	})
	return result, nil
}
