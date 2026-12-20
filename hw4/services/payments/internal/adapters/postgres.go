package adapters

import (
	"context"
	_ "embed"
	"errors"

	"github.com/dushparra/kpo-2026/hw4/internal/contract"
	"github.com/dushparra/kpo-2026/hw4/internal/platform"
	"github.com/dushparra/kpo-2026/hw4/internal/value"
	"github.com/dushparra/kpo-2026/hw4/services/payments/internal/domain"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

//go:embed schema.sql
var Schema string

type Repository struct{ pool *pgxpool.Pool }

func NewRepository(pool *pgxpool.Pool) *Repository { return &Repository{pool} }

func (repository *Repository) Create(ctx context.Context, user value.UserID) (domain.View, bool, error) {
	result, err := repository.pool.Exec(ctx, "INSERT INTO accounts(user_id) VALUES ($1) ON CONFLICT DO NOTHING", user.String())
	if err != nil {
		return domain.View{}, false, err
	}
	view, err := repository.Get(ctx, user)
	return view, result.RowsAffected() == 1, err
}
func (repository *Repository) Get(ctx context.Context, user value.UserID) (domain.View, error) {
	var balance int64
	err := repository.pool.QueryRow(ctx, "SELECT balance FROM accounts WHERE user_id=$1", user.String()).Scan(&balance)
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.View{}, value.ErrNotFound
	}
	if err != nil {
		return domain.View{}, err
	}
	account, err := domain.Restore(user, balance)
	return account.View(), err
}

func (repository *Repository) Deposit(ctx context.Context, user value.UserID, amount value.Amount, key value.Key) (domain.View, bool, error) {
	tx, err := repository.pool.Begin(ctx)
	if err != nil {
		return domain.View{}, false, err
	}
	defer platform.Rollback(tx)
	account, err := lockAccount(ctx, tx, user)
	if err != nil {
		return domain.View{}, false, err
	}
	var savedAmount, balanceAfter int64
	err = tx.QueryRow(ctx, "SELECT amount,balance_after FROM topups WHERE user_id=$1 AND idempotency_key=$2", user.String(), key.String()).Scan(&savedAmount, &balanceAfter)
	if err == nil {
		if savedAmount != amount.Cents() {
			return domain.View{}, false, value.ErrConflict
		}
		return domain.View{UserID: user.String(), Balance: balanceAfter}, false, tx.Commit(ctx)
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return domain.View{}, false, err
	}
	if err = account.Deposit(amount); err != nil {
		return domain.View{}, false, err
	}
	view := account.View()
	if _, err = tx.Exec(ctx, "UPDATE accounts SET balance=$2 WHERE user_id=$1", user.String(), view.Balance); err != nil {
		return domain.View{}, false, err
	}
	if _, err = tx.Exec(ctx, "INSERT INTO topups(user_id,idempotency_key,amount,balance_after) VALUES ($1,$2,$3,$4)", user.String(), key.String(), amount.Cents(), view.Balance); err != nil {
		return domain.View{}, false, err
	}
	return view, true, tx.Commit(ctx)
}

func lockAccount(ctx context.Context, tx pgx.Tx, user value.UserID) (domain.Account, error) {
	var balance int64
	err := tx.QueryRow(ctx, "SELECT balance FROM accounts WHERE user_id=$1 FOR UPDATE", user.String()).Scan(&balance)
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.Account{}, value.ErrNotFound
	}
	if err != nil {
		return domain.Account{}, err
	}
	return domain.Restore(user, balance)
}

// Pay использует уникальность order_id и блокировку счёта в общей транзакции Inbox.
func (repository *Repository) Pay(ctx context.Context, tx pgx.Tx, event contract.Event) error {
	if err := event.Validate(contract.Requested); err != nil {
		return err
	}
	inserted, err := tx.Exec(ctx, "INSERT INTO payments(order_id,user_id,amount,result) VALUES ($1,$2,$3,'processing') ON CONFLICT DO NOTHING", event.OrderID, event.UserID, event.Amount)
	if err != nil {
		return err
	}
	if inserted.RowsAffected() == 0 {
		var user string
		var amount int64
		if err = tx.QueryRow(ctx, "SELECT user_id::text,amount FROM payments WHERE order_id=$1", event.OrderID).Scan(&user, &amount); err != nil {
			return err
		}
		if user != event.UserID || amount != event.Amount {
			return value.ErrConflict
		}
		return nil
	}
	user, _ := value.ParseUserID(event.UserID)
	amount, _ := value.NewAmount(event.Amount)
	account, err := lockAccount(ctx, tx, user)
	result, reason := contract.Failed, contract.NoAccount
	if err == nil {
		err = account.Withdraw(amount)
		result, reason = contract.Failed, contract.NoFunds
		if err == nil {
			result, reason = contract.Succeeded, ""
			_, err = tx.Exec(ctx, "UPDATE accounts SET balance=$2 WHERE user_id=$1", user.String(), account.View().Balance)
		}
	}
	if err != nil && !errors.Is(err, value.ErrNotFound) && !errors.Is(err, domain.ErrNoFunds) {
		return err
	}
	if _, err = tx.Exec(ctx, "UPDATE payments SET result=$2,reason=$3 WHERE order_id=$1", event.OrderID, result, reason); err != nil {
		return err
	}
	return platform.Enqueue(ctx, tx, event.Complete(result, reason))
}
