package application

import (
	"context"

	"github.com/dushparra/kpo-2026/hw4/internal/value"
	"github.com/dushparra/kpo-2026/hw4/services/payments/internal/domain"
)

type Repository interface {
	// Create возвращает независимый снимок и признак нового счёта.
	Create(context.Context, value.UserID) (domain.View, bool, error)
	Get(context.Context, value.UserID) (domain.View, error)
	// Deposit атомарно меняет баланс и сохраняет результат по ключу.
	Deposit(context.Context, value.UserID, value.Amount, value.Key) (domain.View, bool, error)
}
type Service struct{ repository Repository }

func NewService(repository Repository) *Service { return &Service{repository} }
func (service *Service) Create(ctx context.Context, user value.UserID) (domain.View, bool, error) {
	return service.repository.Create(ctx, user)
}
func (service *Service) Get(ctx context.Context, user value.UserID) (domain.View, error) {
	return service.repository.Get(ctx, user)
}
func (service *Service) Deposit(ctx context.Context, user value.UserID, amount value.Amount, key value.Key) (domain.View, bool, error) {
	return service.repository.Deposit(ctx, user, amount, key)
}
