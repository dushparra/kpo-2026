package platform

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/dushparra/kpo-2026/hw4/internal/contract"
	"github.com/dushparra/kpo-2026/hw4/internal/value"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

//go:embed schema.sql
var messagingSchema string

func Rollback(tx pgx.Tx) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	_ = tx.Rollback(ctx)
}

func OpenDB(ctx context.Context, url string) (*pgxpool.Pool, error) {
	config, err := pgxpool.ParseConfig(url)
	if err != nil {
		return nil, err
	}
	config.MaxConns = 12
	config.ConnConfig.ConnectTimeout = 3 * time.Second
	pool, err := pgxpool.NewWithConfig(ctx, config)
	if err != nil {
		return nil, err
	}
	if err = pool.Ping(ctx); err != nil {
		pool.Close()
		return nil, err
	}
	return pool, nil
}

// Migrate сериализует запуск нескольких экземпляров одного сервиса.
func Migrate(ctx context.Context, pool *pgxpool.Pool, schema string) error {
	tx, err := pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer Rollback(tx)
	if _, err = tx.Exec(ctx, "SELECT pg_advisory_xact_lock(847423)"); err != nil {
		return err
	}
	if _, err = tx.Exec(ctx, messagingSchema+"\n"+schema); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func Enqueue(ctx context.Context, tx pgx.Tx, event contract.Event) error {
	payload, err := json.Marshal(event)
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, "INSERT INTO outbox(message_id,payload) VALUES ($1,$2)", event.MessageID, payload)
	return err
}

// Receive подтверждает durable-приём только после успешной записи Inbox.
func Receive(ctx context.Context, pool *pgxpool.Pool, event contract.Event) error {
	payload, err := json.Marshal(event)
	if err != nil {
		return err
	}
	_, err = pool.Exec(ctx, "INSERT INTO inbox(message_id,payload) VALUES ($1,$2) ON CONFLICT DO NOTHING", event.MessageID, payload)
	if err != nil {
		return err
	}
	var matches bool
	if err = pool.QueryRow(ctx, "SELECT payload=$2::jsonb FROM inbox WHERE message_id=$1", event.MessageID, payload).Scan(&matches); err != nil {
		return err
	}
	if !matches {
		return value.ErrConflict
	}
	return nil
}

type InboxHandler func(context.Context, pgx.Tx, contract.Event) error

// ProcessInbox держит блокировку сообщения до завершения бизнес-транзакции.
// При откате остаются прежними Inbox, баланс, результат и Outbox.
func ProcessInbox(ctx context.Context, pool *pgxpool.Pool, kind string, handle InboxHandler) (bool, error) {
	tx, err := pool.Begin(ctx)
	if err != nil {
		return false, err
	}
	defer Rollback(tx)
	var id string
	var payload []byte
	err = tx.QueryRow(ctx, "SELECT message_id,payload FROM inbox WHERE processed_at IS NULL AND rejected_at IS NULL ORDER BY received_at,message_id LIMIT 1 FOR UPDATE SKIP LOCKED").Scan(&id, &payload)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	// Savepoint позволяет сохранить отказ Inbox, откатив изменения обработчика.
	operation, err := tx.Begin(ctx)
	if err != nil {
		return false, err
	}
	event, err := contract.Decode(payload, kind)
	if err == nil {
		err = handle(ctx, operation, event)
	}
	if errors.Is(err, value.ErrInvalid) || errors.Is(err, value.ErrConflict) {
		if rollbackErr := operation.Rollback(ctx); rollbackErr != nil {
			return false, rollbackErr
		}
		// Ошибочный контракт сохраняется для диагностики и не блокирует очередь.
		if _, dbErr := tx.Exec(ctx, "UPDATE inbox SET rejected_at=now(),last_error=$2 WHERE message_id=$1", id, err.Error()); dbErr != nil {
			return false, dbErr
		}
		return true, tx.Commit(ctx)
	}
	if err != nil {
		return false, err
	}
	if err = operation.Commit(ctx); err != nil {
		return false, err
	}
	if _, err = tx.Exec(ctx, "UPDATE inbox SET processed_at=now() WHERE message_id=$1", id); err != nil {
		return false, err
	}
	if err = tx.Commit(ctx); err != nil {
		return false, err
	}
	slog.InfoContext(ctx, "message processed", "message_id", event.MessageID, "order_id", event.OrderID, "correlation_id", event.CorrelationID, "type", event.Type, "result", event.Result)
	return true, nil
}

type Publisher interface {
	Publish(context.Context, contract.Event) error
}

// RelayOnce допускает повторную публикацию после потери подтверждения или commit.
func RelayOnce(ctx context.Context, pool *pgxpool.Pool, publisher Publisher) (bool, error) {
	tx, err := pool.Begin(ctx)
	if err != nil {
		return false, err
	}
	defer Rollback(tx)
	var payload []byte
	var id string
	var attempts int
	err = tx.QueryRow(ctx, "SELECT message_id,payload,attempts FROM outbox WHERE published_at IS NULL AND next_attempt_at<=now() ORDER BY created_at,message_id LIMIT 1 FOR UPDATE SKIP LOCKED").Scan(&id, &payload, &attempts)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	var event contract.Event
	if err = json.Unmarshal(payload, &event); err != nil {
		return false, fmt.Errorf("decode outbox: %w", err)
	}
	publishCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	publishErr := publisher.Publish(publishCtx, event)
	cancel()
	if publishErr == nil {
		_, err = tx.Exec(ctx, "UPDATE outbox SET published_at=now(),attempts=attempts+1,last_error='' WHERE message_id=$1", id)
	} else {
		delay := time.Duration(1<<min(attempts, 5)) * time.Second
		_, err = tx.Exec(ctx, "UPDATE outbox SET attempts=attempts+1,last_error=$2,next_attempt_at=now()+$3::interval WHERE message_id=$1", id, publishErr.Error(), delay.String())
	}
	if err != nil {
		return false, err
	}
	if err = tx.Commit(ctx); err != nil {
		return false, err
	}
	return true, publishErr
}
