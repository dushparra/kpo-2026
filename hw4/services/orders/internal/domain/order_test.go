package domain_test

import (
	"testing"
	"time"

	"github.com/dushparra/kpo-2026/hw4/internal/testutil"
	"github.com/dushparra/kpo-2026/hw4/internal/value"
	"github.com/dushparra/kpo-2026/hw4/services/orders/internal/domain"
)

func newOrder(t *testing.T) domain.Order {
	t.Helper()
	order, err := domain.Create(testutil.User(t, "1"), testutil.Amount(t, 100), "  Книга  ")
	if err != nil {
		t.Fatal(err)
	}
	return order
}

func paymentResult(t *testing.T, order domain.Order, successful bool, reason string) domain.PaymentResult {
	t.Helper()
	view := order.View()
	return domain.PaymentResult{
		OrderID:    order.ID(),
		UserID:     testutil.User(t, view.UserID),
		Amount:     testutil.Amount(t, view.Amount),
		Successful: successful,
		Reason:     reason,
	}
}

func TestOrderLifecycleAndRepeatedResults(t *testing.T) {
	t.Parallel()
	for _, input := range []struct {
		name       string
		successful bool
		reason     string
	}{
		{"paid", true, ""},
		{"insufficient funds", false, domain.NoFunds},
		{"account missing", false, domain.NoAccount},
	} {
		t.Run(input.name, func(t *testing.T) {
			t.Parallel()
			order := newOrder(t)
			if view := order.View(); view.Status != domain.New || view.Description != "Книга" {
				t.Fatal(view)
			}
			result := paymentResult(t, order, input.successful, input.reason)
			if err := order.Complete(result); err != nil {
				t.Fatal(err)
			}
			if err := order.Complete(result); err != nil {
				t.Fatal("replay", err)
			}
			if order.View().Status == domain.New {
				t.Fatal("not completed")
			}
			restored, err := domain.Restore(order.View())
			if err != nil || restored.View() != order.View() {
				t.Fatal("restore", err)
			}
			conflicting := paymentResult(t, order, !input.successful, "")
			if !conflicting.Successful {
				conflicting.Reason = domain.NoAccount
			}
			if err := order.Complete(conflicting); err == nil {
				t.Fatal("terminal state overwritten")
			}
		})
	}
}

func TestInvalidResultPreservesOrder(t *testing.T) {
	t.Parallel()
	for name, modify := range map[string]func(*domain.PaymentResult){
		"foreign user":         func(result *domain.PaymentResult) { result.UserID = testutil.User(t, "2") },
		"foreign order":        func(result *domain.PaymentResult) { result.OrderID = value.NewID() },
		"different amount":     func(result *domain.PaymentResult) { result.Amount = testutil.Amount(t, 101) },
		"zero user":            func(result *domain.PaymentResult) { result.UserID = value.UserID{} },
		"zero order":           func(result *domain.PaymentResult) { result.OrderID = value.ID{} },
		"zero amount":          func(result *domain.PaymentResult) { result.Amount = value.Amount{} },
		"success with failure": func(result *domain.PaymentResult) { result.Reason = domain.NoFunds },
		"unknown failure":      func(result *domain.PaymentResult) { result.Successful = false; result.Reason = "other" },
		"missing failure":      func(result *domain.PaymentResult) { result.Successful = false },
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			order := newOrder(t)
			before := order.View()
			result := paymentResult(t, order, true, "")
			modify(&result)
			if err := order.Complete(result); err == nil {
				t.Fatal("accepted invalid result")
			}
			if order.View() != before {
				t.Fatal("failed operation changed order")
			}
		})
	}
}

func TestOrderRejectsInvalidCreationAndSnapshots(t *testing.T) {
	t.Parallel()
	for _, args := range []struct {
		user        value.UserID
		amount      value.Amount
		description string
	}{
		{value.UserID{}, testutil.Amount(t, 1), "a"},
		{testutil.User(t, "1"), value.Amount{}, "a"},
		{testutil.User(t, "1"), testutil.Amount(t, 1), " "},
	} {
		if _, err := domain.Create(args.user, args.amount, args.description); err == nil {
			t.Fatal("accepted invalid order")
		}
	}
	order := newOrder(t)
	for _, modify := range []func(*domain.View){
		func(view *domain.View) { view.ID = "bad" },
		func(view *domain.View) { view.UserID = "0" },
		func(view *domain.View) { view.Amount = 0 },
		func(view *domain.View) { view.Description = "" },
		func(view *domain.View) { view.Status = "other" },
		func(view *domain.View) { view.CreatedAt = time.Time{} },
	} {
		view := order.View()
		modify(&view)
		if _, err := domain.Restore(view); err == nil {
			t.Fatal("accepted invalid snapshot")
		}
	}
}
