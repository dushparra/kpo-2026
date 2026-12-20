// Package testutil изолирует интеграционные проверки в отдельных схемах PostgreSQL.
package testutil

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/dushparra/kpo-2026/hw4/internal/platform"
	"github.com/dushparra/kpo-2026/hw4/internal/value"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

func DB(t *testing.T, service, schema string) *pgxpool.Pool {
	t.Helper()
	if os.Getenv("HW4_INTEGRATION") != "1" {
		t.Skip("для PostgreSQL-проверок задайте HW4_INTEGRATION=1")
	}
	port := "15433"
	if service == "payments" {
		port = "15434"
	}
	url := platform.Env("TEST_"+map[string]string{"orders": "ORDERS", "payments": "PAYMENTS"}[service]+"_DATABASE_URL", "postgres://market:market@localhost:"+port+"/"+service+"?sslmode=disable")
	config, err := pgxpool.ParseConfig(url)
	if err != nil {
		t.Fatal(err)
	}
	config.MaxConns = 4
	admin, err := pgxpool.NewWithConfig(t.Context(), config)
	if err != nil {
		t.Fatal(err)
	}
	name := "test_" + value.NewID().String()
	identifier := pgx.Identifier{name}.Sanitize()
	if _, err = admin.Exec(t.Context(), "CREATE SCHEMA "+identifier); err != nil {
		admin.Close()
		t.Fatal(err)
	}
	config = config.Copy()
	config.ConnConfig.RuntimeParams["search_path"] = identifier
	pool, err := pgxpool.NewWithConfig(t.Context(), config)
	if err != nil {
		admin.Close()
		t.Fatal(err)
	}
	t.Cleanup(func() {
		pool.Close()
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if _, err := admin.Exec(ctx, "DROP SCHEMA "+identifier+" CASCADE"); err != nil {
			t.Error(err)
		}
		admin.Close()
	})
	if err = platform.Migrate(t.Context(), pool, schema); err != nil {
		t.Fatal(err)
	}
	return pool
}

func User(t *testing.T, raw string) value.UserID {
	t.Helper()
	value, err := value.ParseUserID(raw)
	if err != nil {
		t.Fatal(err)
	}
	return value
}
func Amount(t *testing.T, cents int64) value.Amount {
	t.Helper()
	amount, err := value.NewAmount(cents)
	if err != nil {
		t.Fatal(err)
	}
	return amount
}
func Key(t *testing.T, raw string) value.Key {
	t.Helper()
	key, err := value.ParseKey(raw)
	if err != nil {
		t.Fatal(err)
	}
	return key
}

func Count(t *testing.T, pool *pgxpool.Pool, query string, args ...any) int {
	t.Helper()
	var n int
	if err := pool.QueryRow(t.Context(), query, args...).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}
