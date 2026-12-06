package gateway

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io/fs"
	"strconv"
	"strings"
	"time"

	"github.com/dushparra/kpo-2026/hw3/internal/disk"
	"github.com/dushparra/kpo-2026/hw3/internal/protocol"
)

var (
	errUnknownSubmission = errors.New("submission not found")
	errKeyConflict       = errors.New("idempotency key is already associated with different input")
)

type studentID struct{ number uint64 }

func parseStudentID(value string) (studentID, error) {
	value = strings.TrimSpace(value)
	for _, ch := range value {
		if ch < '0' || ch > '9' {
			return studentID{}, protocol.ErrInvalidID
		}
	}
	n, err := strconv.ParseUint(value, 10, 64)
	if err != nil || n == 0 {
		return studentID{}, protocol.ErrInvalidID
	}
	return studentID{n}, nil
}

func (id studentID) String() string { return strconv.FormatUint(id.number, 10) }

type submission struct {
	ID          string    `json:"id"`
	StudentID   string    `json:"student_id"`
	Assignment  string    `json:"assignment_id"`
	Filename    string    `json:"filename"`
	SubmittedAt time.Time `json:"submitted_at"`
}

type record struct {
	submission
	Digest string `json:"sha256"`
}

type upload struct {
	student    studentID
	assignment protocol.AssignmentID
	filename   string
	payload    []byte
	key        string
}

func newRecord(id protocol.SubmissionID, input upload) record {
	digest := sha256.Sum256(input.payload)
	return record{
		submission: submission{
			ID: id.String(), StudentID: input.student.String(), Assignment: input.assignment.String(),
			Filename: input.filename, SubmittedAt: time.Now().UTC(),
		},
		Digest: hex.EncodeToString(digest[:]),
	}
}

func (r record) matches(other record) bool {
	return r.Digest == other.Digest && r.StudentID == other.StudentID &&
		r.Assignment == other.Assignment && r.Filename == other.Filename
}

type fileSubmissions struct{ dir disk.Directory }

func (s fileSubmissions) create(value record) (bool, error) {
	return disk.CreateJSON(s.dir, value.ID+".json", value)
}

func (s fileSubmissions) get(id protocol.SubmissionID) (record, error) {
	saved, err := disk.ReadJSON[record](s.dir, id.String()+".json")
	if errors.Is(err, fs.ErrNotExist) {
		err = errUnknownSubmission
	}
	return saved, err
}

func (s fileSubmissions) list() ([]record, error) {
	return disk.ListJSON[record](s.dir, func(name string) bool { return strings.HasSuffix(name, ".json") })
}
