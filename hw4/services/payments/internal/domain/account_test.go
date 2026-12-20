package domain_test

import (
	"errors"
	"testing"

	"github.com/dushparra/kpo-2026/hw4/internal/testutil"
	"github.com/dushparra/kpo-2026/hw4/internal/value"
	"github.com/dushparra/kpo-2026/hw4/services/payments/internal/domain"
)

func TestAccountPreservesMoneyAndRejectsFailedOperations(t *testing.T) {
	t.Parallel()
	user := testutil.User(t, "1")
	account, err := domain.Restore(user, 0)
	if err != nil {
		t.Fatal(err)
	}
	if err = account.Deposit(testutil.Amount(t, 100)); err != nil {
		t.Fatal(err)
	}
	if err = account.Withdraw(testutil.Amount(t, 70)); err != nil {
		t.Fatal(err)
	}
	if account.View().Balance != 30 || account.View().UserID != "1" {
		t.Fatal(account.View())
	}
	if err = account.Withdraw(testutil.Amount(t, 31)); !errors.Is(err, domain.ErrNoFunds) {
		t.Fatal(err)
	}
	if err = account.Deposit(testutil.Amount(t, value.MaxMoney)); !errors.Is(err, value.ErrInvalid) {
		t.Fatal(err)
	}
	if account.View().Balance != 30 {
		t.Fatal("failed operation changed balance")
	}
	if account.Deposit(value.Amount{}) == nil || account.Withdraw(value.Amount{}) == nil {
		t.Fatal("accepted zero amount")
	}
	if err = account.Withdraw(testutil.Amount(t, 30)); err != nil || account.View().Balance != 0 {
		t.Fatal("exact balance", err)
	}
}
func TestAccountRejectsInvalidSnapshot(t *testing.T) {
	t.Parallel()
	for _, input := range []struct {
		user    value.UserID
		balance int64
	}{{value.UserID{}, 0}, {testutil.User(t, "1"), -1}, {testutil.User(t, "1"), value.MaxMoney + 1}} {
		if _, err := domain.Restore(input.user, input.balance); err == nil {
			t.Fatal("invalid snapshot")
		}
	}
}
