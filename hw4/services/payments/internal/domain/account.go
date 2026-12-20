package domain

import (
	"errors"

	"github.com/dushparra/kpo-2026/hw4/internal/value"
)

var ErrNoFunds = errors.New("недостаточно средств")

type Account struct {
	user    value.UserID
	balance int64
}
type View struct {
	UserID  string `json:"user_id"`
	Balance int64  `json:"balance"`
}

func Restore(user value.UserID, balance int64) (Account, error) {
	if !user.Valid() || balance < 0 || balance > value.MaxMoney {
		return Account{}, value.ErrInvalid
	}
	return Account{user, balance}, nil
}
func (account Account) View() View { return View{account.user.String(), account.balance} }
func (account *Account) Deposit(amount value.Amount) error {
	if !amount.Valid() || amount.Cents() > value.MaxMoney-account.balance {
		return value.ErrInvalid
	}
	account.balance += amount.Cents()
	return nil
}
func (account *Account) Withdraw(amount value.Amount) error {
	if !amount.Valid() {
		return value.ErrInvalid
	}
	if amount.Cents() > account.balance {
		return ErrNoFunds
	}
	account.balance -= amount.Cents()
	return nil
}
