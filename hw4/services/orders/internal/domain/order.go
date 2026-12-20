package domain

import (
	"time"

	"github.com/dushparra/kpo-2026/hw4/internal/value"
)

const (
	New       = "NEW"
	Finished  = "FINISHED"
	Cancelled = "CANCELLED"
	NoAccount = "account_not_found"
	NoFunds   = "insufficient_funds"
)

// PaymentResult описывает итог бизнес-операции после проверки входящего сообщения.
type PaymentResult struct {
	OrderID    value.ID
	UserID     value.UserID
	Amount     value.Amount
	Successful bool
	Reason     string
}

// Order возвращается из репозитория независимым значением.
type Order struct {
	id          value.ID
	user        value.UserID
	amount      value.Amount
	description string
	status      string
	reason      string
	created     time.Time
}

type View struct {
	ID          string    `json:"id"`
	UserID      string    `json:"user_id"`
	Amount      int64     `json:"amount"`
	Description string    `json:"description"`
	Status      string    `json:"status"`
	Reason      string    `json:"reason,omitempty"`
	CreatedAt   time.Time `json:"created_at"`
}

func Create(user value.UserID, amount value.Amount, description string) (Order, error) {
	text, err := value.Description(description)
	if err != nil || !user.Valid() || !amount.Valid() {
		return Order{}, value.ErrInvalid
	}
	return Order{id: value.NewID(), user: user, amount: amount, description: text, status: New, created: time.Now().UTC()}, nil
}

func Restore(view View) (Order, error) {
	id, idErr := value.ParseID(view.ID)
	user, userErr := value.ParseUserID(view.UserID)
	amount, amountErr := value.NewAmount(view.Amount)
	description, descriptionErr := value.Description(view.Description)
	if idErr != nil || userErr != nil || amountErr != nil || descriptionErr != nil || view.CreatedAt.IsZero() {
		return Order{}, value.ErrInvalid
	}
	validStatus := view.Status == New && view.Reason == "" || view.Status == Finished && view.Reason == "" || view.Status == Cancelled && (view.Reason == NoAccount || view.Reason == NoFunds)
	if !validStatus {
		return Order{}, value.ErrInvalid
	}
	return Order{id: id, user: user, amount: amount, description: description, status: view.Status, reason: view.Reason, created: view.CreatedAt}, nil
}

func (order Order) View() View {
	return View{ID: order.id.String(), UserID: order.user.String(), Amount: order.amount.Cents(), Description: order.description, Status: order.status, Reason: order.reason, CreatedAt: order.created}
}
func (order Order) ID() value.ID { return order.id }

// Complete допускает повтор того же результата и защищает конечное состояние.
func (order *Order) Complete(result PaymentResult) error {
	if !result.OrderID.Valid() || !result.UserID.Valid() || !result.Amount.Valid() {
		return value.ErrInvalid
	}
	if result.Successful && result.Reason != "" || !result.Successful && result.Reason != NoAccount && result.Reason != NoFunds {
		return value.ErrInvalid
	}
	if result.OrderID != order.id || result.UserID != order.user || result.Amount != order.amount {
		return value.ErrConflict
	}
	status := Cancelled
	if result.Successful {
		status = Finished
	}
	if order.status != New && (order.status != status || order.reason != result.Reason) {
		return value.ErrConflict
	}
	order.status = status
	order.reason = result.Reason
	return nil
}
