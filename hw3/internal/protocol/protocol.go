package protocol

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"time"
)

const MaxArtifactBytes = 8 << 20

var ErrInvalidID = errors.New("неверный идентификатор")

type SubmissionID struct{ value string }

func NewSubmissionID() SubmissionID {
	var random [16]byte
	rand.Read(random[:])
	return SubmissionID{hex.EncodeToString(random[:])}
}

// SubmissionIDForKey даёт один и тот же ID при повторной отправке с тем же ключом.
func SubmissionIDForKey(key string) SubmissionID {
	digest := sha256.Sum256([]byte(key))
	return SubmissionID{hex.EncodeToString(digest[:16])}
}

func ParseSubmissionID(value string) (SubmissionID, error) {
	if len(value) != 32 {
		return SubmissionID{}, ErrInvalidID
	}
	for _, ch := range value {
		if !(ch >= '0' && ch <= '9' || ch >= 'a' && ch <= 'f') {
			return SubmissionID{}, ErrInvalidID
		}
	}
	return SubmissionID{value}, nil
}

func (id SubmissionID) String() string { return id.value }

type AssignmentID struct{ value string }

func ParseAssignmentID(value string) (AssignmentID, error) {
	if len(value) == 0 || len(value) > 64 {
		return AssignmentID{}, ErrInvalidID
	}
	for i, ch := range value {
		letterOrDigit := ch >= 'a' && ch <= 'z' || ch >= 'A' && ch <= 'Z' || ch >= '0' && ch <= '9'
		if !letterOrDigit && !(i > 0 && (ch == '-' || ch == '_')) {
			return AssignmentID{}, ErrInvalidID
		}
	}
	return AssignmentID{value}, nil
}

func (id AssignmentID) String() string { return id.value }

type AnalysisRequest struct {
	Filename string `json:"filename"`
}

type Check struct {
	Name   string `json:"name"`
	Passed bool   `json:"passed"`
	Detail string `json:"detail"`
}

type Report struct {
	SubmissionID string    `json:"submission_id"`
	AssignmentID string    `json:"assignment_id"`
	Successful   bool      `json:"successful"`
	CheckedAt    time.Time `json:"checked_at"`
	Checks       []Check   `json:"checks"`
}

// AllChecksPassed возвращает true, если в отчёте есть проверки и все они пройдены.
func (r Report) AllChecksPassed() bool {
	for _, check := range r.Checks {
		if !check.Passed {
			return false
		}
	}
	return len(r.Checks) > 0
}
