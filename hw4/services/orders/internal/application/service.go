package application

import (
	"context"

	"github.com/dushparra/kpo-2026/hw4/internal/contract"
	"github.com/dushparra/kpo-2026/hw4/internal/value"
	"github.com/dushparra/kpo-2026/hw4/services/orders/internal/domain"
)

type Repository interface {
	// Create атомарно сохраняет заказ и исходящее событие.
	// Повтор ключа возвращает прежнее независимое значение и created=false.
	Create(context.Context, domain.Order, value.Key, contract.Event) (domain.Order, bool, error)
	Get(context.Context, value.UserID, value.ID) (domain.Order, error)
	List(context.Context, value.UserID) ([]domain.Order, error)
}
type Service struct{ repository Repository }

func NewService(repository Repository) *Service { return &Service{repository} }
func (service *Service) Create(ctx context.Context, user value.UserID, amount value.Amount, description string, key value.Key, correlation string) (domain.View, bool, error) {
	order, err := domain.Create(user, amount, description)
	if err != nil {
		return domain.View{}, false, err
	}
	event := contract.Request(order.ID(), user, amount, correlation)
	saved, created, err := service.repository.Create(ctx, order, key, event)
	return saved.View(), created, err
}
func (service *Service) Get(ctx context.Context, user value.UserID, id value.ID) (domain.View, error) {
	order, err := service.repository.Get(ctx, user, id)
	return order.View(), err
}
func (service *Service) List(ctx context.Context, user value.UserID) ([]domain.View, error) {
	orders, err := service.repository.List(ctx, user)
	if err != nil {
		return nil, err
	}
	views := make([]domain.View, 0, len(orders))
	for _, order := range orders {
		views = append(views, order.View())
	}
	return views, nil
}
