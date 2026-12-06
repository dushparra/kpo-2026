package analyze

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/dushparra/kpo-2026/hw3/internal/buildcheck"
	"github.com/dushparra/kpo-2026/hw3/internal/protocol"
)

var errReportNotFound = errors.New("report not found")

type artifacts interface {
	Get(context.Context, protocol.SubmissionID) ([]byte, error)
}

type reportRepository interface {
	// create сохраняет первый отчёт для пары задания и сдачи.
	// Если отчёт уже есть, возвращает false без ошибки.
	create(protocol.AssignmentID, protocol.SubmissionID, protocol.Report) (bool, error)
	// get возвращает независимое значение или errReportNotFound.
	get(protocol.AssignmentID, protocol.SubmissionID) (protocol.Report, error)
	// list возвращает независимые копии отчётов по заданию.
	list(protocol.AssignmentID) ([]protocol.Report, error)
}

type service struct {
	reports reportRepository
	source  artifacts
}

func newService(reports reportRepository, source artifacts) service {
	return service{reports: reports, source: source}
}

func (s service) list(assignment protocol.AssignmentID) ([]protocol.Report, error) {
	return s.reports.list(assignment)
}

func (s service) get(assignment protocol.AssignmentID, id protocol.SubmissionID) (protocol.Report, error) {
	return s.reports.get(assignment, id)
}

func (s service) analyze(ctx context.Context, assignment protocol.AssignmentID, id protocol.SubmissionID, filename string) (protocol.Report, bool, error) {
	existing, err := s.get(assignment, id)
	if err == nil {
		return existing, false, nil
	}
	if !errors.Is(err, errReportNotFound) {
		return protocol.Report{}, false, err
	}
	content, err := s.source.Get(ctx, id)
	if err != nil {
		return protocol.Report{}, false, &artifactError{err}
	}
	findings := buildcheck.Check(filename, content)
	report := protocol.Report{
		SubmissionID: id.String(),
		AssignmentID: assignment.String(),
		CheckedAt:    time.Now().UTC(),
		Checks:       make([]protocol.Check, 0, len(findings)),
	}
	for _, finding := range findings {
		report.Checks = append(report.Checks, protocol.Check{
			Name: finding.Name, Passed: finding.Passed, Detail: finding.Detail,
		})
	}
	report.Successful = report.AllChecksPassed()
	if err := ctx.Err(); err != nil {
		return protocol.Report{}, false, err
	}
	created, err := s.reports.create(assignment, id, report)
	if err != nil {
		return protocol.Report{}, false, fmt.Errorf("save report: %w", err)
	}
	// Если параллельный запрос уже сохранил отчёт, возвращаем его.
	if !created {
		report, err = s.get(assignment, id)
		return report, false, err
	}
	return report, true, nil
}

type artifactError struct{ err error }

func (e *artifactError) Error() string { return e.err.Error() }
