package analyze

import (
	"errors"
	"io/fs"
	"strings"

	"github.com/dushparra/kpo-2026/hw3/internal/disk"
	"github.com/dushparra/kpo-2026/hw3/internal/protocol"
)

type fileReports struct{ dir disk.Directory }

func (r fileReports) create(assignment protocol.AssignmentID, id protocol.SubmissionID, report protocol.Report) (bool, error) {
	return disk.CreateJSON(r.dir, reportName(assignment, id), report)
}

func (r fileReports) get(assignment protocol.AssignmentID, id protocol.SubmissionID) (protocol.Report, error) {
	report, err := disk.ReadJSON[protocol.Report](r.dir, reportName(assignment, id))
	if errors.Is(err, fs.ErrNotExist) {
		err = errReportNotFound
	}
	return report, err
}

func (r fileReports) list(assignment protocol.AssignmentID) ([]protocol.Report, error) {
	prefix := assignment.String() + "."
	return disk.ListJSON[protocol.Report](r.dir, func(name string) bool {
		return strings.HasPrefix(name, prefix) && strings.HasSuffix(name, ".json")
	})
}

func reportName(assignment protocol.AssignmentID, id protocol.SubmissionID) string {
	return assignment.String() + "." + id.String() + ".json"
}
