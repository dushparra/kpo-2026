package adapters

import (
	"context"
	_ "embed"
	"errors"

	"github.com/dushparra/kpo-2026/hw4/internal/contract"
	"github.com/dushparra/kpo-2026/hw4/internal/platform"
	"github.com/dushparra/kpo-2026/hw4/internal/value"
	"github.com/dushparra/kpo-2026/hw4/services/orders/internal/domain"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

//go:embed schema.sql
var Schema string

type Repository struct{ pool *pgxpool.Pool }

func NewRepository(pool *pgxpool.Pool) *Repository { return &Repository{pool} }

const columns = "id,user_id::text,amount,description,status,reason,created_at"

func scanOrder(row pgx.Row) (domain.Order, error) {
	var view domain.View
	if err := row.Scan(&view.ID, &view.UserID, &view.Amount, &view.Description, &view.Status, &view.Reason, &view.CreatedAt); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.Order{}, value.ErrNotFound
		}
		return domain.Order{}, err
	}
	return domain.Restore(view)
}

func (repository *Repository) Create(ctx context.Context, order domain.Order, key value.Key, event contract.Event) (domain.Order, bool, error) {
	tx, err := repository.pool.Begin(ctx)
	if err != nil {
		return domain.Order{}, false, err
	}
	defer platform.Rollback(tx)
	view := order.View()
	saved, err := scanOrder(tx.QueryRow(ctx, "INSERT INTO orders(id,user_id,amount,description,status,idempotency_key,created_at) VALUES ($1,$2,$3,$4,'NEW',$5,$6) ON CONFLICT(user_id,idempotency_key) DO NOTHING RETURNING "+columns, view.ID, view.UserID, view.Amount, view.Description, key.String(), view.CreatedAt))
	created := !errors.Is(err, value.ErrNotFound)
	if !created {
		saved, err = scanOrder(tx.QueryRow(ctx, "SELECT "+columns+" FROM orders WHERE user_id=$1 AND idempotency_key=$2", view.UserID, key.String()))
		if err == nil && (saved.View().Amount != view.Amount || saved.View().Description != view.Description) {
			err = value.ErrConflict
		}
	}
	if err != nil {
		return domain.Order{}, false, err
	}
	if created {
		if err = platform.Enqueue(ctx, tx, event); err != nil {
			return domain.Order{}, false, err
		}
	}
	return saved, created, tx.Commit(ctx)
}

func (repository *Repository) Get(ctx context.Context, user value.UserID, id value.ID) (domain.Order, error) {
	return scanOrder(repository.pool.QueryRow(ctx, "SELECT "+columns+" FROM orders WHERE user_id=$1 AND id=$2", user.String(), id.String()))
}
func (repository *Repository) List(ctx context.Context, user value.UserID) ([]domain.Order, error) {
	rows, err := repository.pool.Query(ctx, "SELECT "+columns+" FROM orders WHERE user_id=$1 ORDER BY created_at,id", user.String())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	orders := make([]domain.Order, 0)
	for rows.Next() {
		order, err := scanOrder(rows)
		if err != nil {
			return nil, err
		}
		orders = append(orders, order)
	}
	return orders, rows.Err()
}

func (repository *Repository) Apply(ctx context.Context, tx pgx.Tx, event contract.Event) error {
	if err := event.Validate(contract.Completed); err != nil {
		return err
	}
	order, err := scanOrder(tx.QueryRow(ctx, "SELECT "+columns+" FROM orders WHERE id=$1 FOR UPDATE", event.OrderID))
	if errors.Is(err, value.ErrNotFound) {
		return value.ErrInvalid
	}
	if err != nil {
		return err
	}
	id, _ := value.ParseID(event.OrderID)
	user, _ := value.ParseUserID(event.UserID)
	amount, _ := value.NewAmount(event.Amount)
	result := domain.PaymentResult{OrderID: id, UserID: user, Amount: amount, Successful: event.Result == contract.Succeeded, Reason: event.Reason}
	if err = order.Complete(result); err != nil {
		return err
	}
	view := order.View()
	_, err = tx.Exec(ctx, "UPDATE orders SET status=$2,reason=$3 WHERE id=$1", view.ID, view.Status, view.Reason)
	return err
}
