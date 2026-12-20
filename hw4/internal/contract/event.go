// Package contract определяет версионируемый формат событий между сервисами.
package contract

import (
	"bytes"
	"encoding/json"
	"io"
	"time"

	"github.com/dushparra/kpo-2026/hw4/internal/value"
)

const (
	Requested     = "payment.requested"
	Completed     = "payment.completed"
	RequestsQueue = "vyshmarket.payment.requests"
	ResultsQueue  = "vyshmarket.payment.results"
	Succeeded     = "succeeded"
	Failed        = "failed"
	NoAccount     = "account_not_found"
	NoFunds       = "insufficient_funds"
)

type Event struct {
	MessageID     string    `json:"message_id"`
	Type          string    `json:"type"`
	Version       int       `json:"version"`
	OccurredAt    time.Time `json:"occurred_at"`
	CorrelationID string    `json:"correlation_id"`
	OrderID       string    `json:"order_id"`
	UserID        string    `json:"user_id"`
	Amount        int64     `json:"amount"`
	Result        string    `json:"result,omitempty"`
	Reason        string    `json:"reason,omitempty"`
}

func Request(orderID value.ID, userID value.UserID, amount value.Amount, correlation string) Event {
	return Event{MessageID: value.NewID().String(), Type: Requested, Version: 1, OccurredAt: time.Now().UTC(), CorrelationID: correlation, OrderID: orderID.String(), UserID: userID.String(), Amount: amount.Cents()}
}

func (event Event) Complete(result, reason string) Event {
	event.MessageID = value.NewID().String()
	event.Type = Completed
	event.OccurredAt = time.Now().UTC()
	event.Result = result
	event.Reason = reason
	return event
}

func Decode(raw []byte, kind string) (Event, error) {
	var event Event
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&event) != nil || decoder.Decode(new(any)) != io.EOF {
		return Event{}, value.ErrInvalid
	}
	return event, event.Validate(kind)
}

func (event Event) Validate(kind string) error {
	_, messageErr := value.ParseID(event.MessageID)
	_, orderErr := value.ParseID(event.OrderID)
	user, userErr := value.ParseUserID(event.UserID)
	_, amountErr := value.NewAmount(event.Amount)
	if event.Type != kind || event.Version != 1 || event.OccurredAt.IsZero() || len(event.CorrelationID) > 128 || messageErr != nil || orderErr != nil || userErr != nil || amountErr != nil || user.String() != event.UserID {
		return value.ErrInvalid
	}
	switch kind {
	case Requested:
		if event.Result != "" || event.Reason != "" {
			return value.ErrInvalid
		}
	case Completed:
		if event.Result == Succeeded && event.Reason == "" {
			return nil
		}
		if event.Result != Failed || (event.Reason != NoAccount && event.Reason != NoFunds) {
			return value.ErrInvalid
		}
	default:
		return value.ErrInvalid
	}
	return nil
}

func (event Event) Queue() string {
	if event.Type == Requested {
		return RequestsQueue
	}
	return ResultsQueue
}
