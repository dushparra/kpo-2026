package adapters_test

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/dushparra/kpo-2026/hw4/internal/contract"
	"github.com/dushparra/kpo-2026/hw4/internal/platform"
	"github.com/dushparra/kpo-2026/hw4/internal/testutil"
	"github.com/dushparra/kpo-2026/hw4/internal/value"
	"github.com/dushparra/kpo-2026/hw4/services/payments/internal/adapters"
	"github.com/dushparra/kpo-2026/hw4/services/payments/internal/application"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

func setup(t *testing.T, balance int64) (*pgxpool.Pool, *adapters.Repository) {
	t.Helper()
	pool := testutil.DB(t, "payments", adapters.Schema)
	repository := adapters.NewRepository(pool)
	user := testutil.User(t, "1")
	if _, created, err := repository.Create(t.Context(), user); err != nil || !created {
		t.Fatal(err)
	}
	if balance > 0 {
		if _, _, err := repository.Deposit(t.Context(), user, testutil.Amount(t, balance), testutil.Key(t, "initial")); err != nil {
			t.Fatal(err)
		}
	}
	return pool, repository
}
func event(t *testing.T, user string, amount int64) contract.Event {
	t.Helper()
	return contract.Request(value.NewID(), testutil.User(t, user), testutil.Amount(t, amount), "request")
}
func concurrent(t *testing.T, n int, work func(int) error) {
	t.Helper()
	var group sync.WaitGroup
	failures := make(chan error, n)
	for i := range n {
		group.Go(func() {
			if err := work(i); err != nil {
				failures <- err
			}
		})
	}
	group.Wait()
	close(failures)
	for err := range failures {
		t.Error(err)
	}
}
func drain(t *testing.T, pool *pgxpool.Pool, repository *adapters.Repository) {
	t.Helper()
	concurrent(t, 4, func(_ int) error {
		for {
			worked, err := platform.ProcessInbox(t.Context(), pool, contract.Requested, repository.Pay)
			if err != nil {
				return err
			}
			if !worked {
				return nil
			}
		}
	})
}
func checkBalance(t *testing.T, repository *adapters.Repository, want int64) {
	t.Helper()
	view, err := repository.Get(t.Context(), testutil.User(t, "1"))
	if err != nil || view.Balance != want {
		t.Fatalf("balance=%d want=%d err=%v", view.Balance, want, err)
	}
}

func TestDuplicateMessagesAndBusinessKeysDebitOnce(t *testing.T) {
	t.Parallel()
	pool, repository := setup(t, 1000)
	request := event(t, "1", 100)
	concurrent(t, 20, func(_ int) error { return platform.Receive(t.Context(), pool, request) })
	if testutil.Count(t, pool, "SELECT count(*) FROM inbox") != 1 {
		t.Fatal("message deduplication")
	}
	for range 20 {
		duplicate := request
		duplicate.MessageID = value.NewID().String()
		if err := platform.Receive(t.Context(), pool, duplicate); err != nil {
			t.Fatal(err)
		}
	}
	drain(t, pool, repository)
	checkBalance(t, repository, 900)
	if testutil.Count(t, pool, "SELECT count(*) FROM payments WHERE result='succeeded'") != 1 || testutil.Count(t, pool, "SELECT count(*) FROM outbox") != 1 || testutil.Count(t, pool, "SELECT count(*) FROM inbox WHERE processed_at IS NOT NULL") != 21 {
		t.Fatal("business effect duplicated")
	}
	conflict := request
	conflict.Amount = 101
	if err := platform.Receive(t.Context(), pool, conflict); !errors.Is(err, value.ErrConflict) {
		t.Fatal("same message changed", err)
	}
	conflict.MessageID = value.NewID().String()
	if err := platform.Receive(t.Context(), pool, conflict); err != nil {
		t.Fatal(err)
	}
	drain(t, pool, repository)
	checkBalance(t, repository, 900)
	if testutil.Count(t, pool, "SELECT count(*) FROM inbox WHERE rejected_at IS NOT NULL") != 1 {
		t.Fatal("conflicting operation not rejected")
	}
	// Новый экземпляр репозитория получает дедупликацию из БД после перезапуска.
	restarted := adapters.NewRepository(pool)
	replay := request
	replay.MessageID = value.NewID().String()
	if err := platform.Receive(t.Context(), pool, replay); err != nil {
		t.Fatal(err)
	}
	drain(t, pool, restarted)
	checkBalance(t, restarted, 900)
}

func TestConcurrentDepositsAndPaymentsPreserveAccounting(t *testing.T) {
	t.Parallel()
	pool, repository := setup(t, 10000)
	user := testutil.User(t, "1")
	for range 30 {
		if err := platform.Receive(t.Context(), pool, event(t, "1", 50)); err != nil {
			t.Fatal(err)
		}
	}
	concurrent(t, 24, func(i int) error {
		if i < 20 {
			_, _, err := repository.Deposit(t.Context(), user, testutil.Amount(t, 50), testutil.Key(t, fmt.Sprintf("topup-%d", i)))
			return err
		}
		for {
			worked, err := platform.ProcessInbox(t.Context(), pool, contract.Requested, repository.Pay)
			if err != nil {
				return err
			}
			if !worked {
				return nil
			}
		}
	})
	drain(t, pool, repository)
	checkBalance(t, repository, 9500)
	if testutil.Count(t, pool, "SELECT count(*) FROM payments WHERE result='succeeded'") != 30 {
		t.Fatal("lost payment")
	}
	if testutil.Count(t, pool, "SELECT count(*) FROM topups") != 21 {
		t.Fatal("lost topup")
	}
	var ledger int64
	if err := pool.QueryRow(t.Context(), "SELECT (SELECT sum(amount) FROM topups)-(SELECT sum(amount) FROM payments WHERE result='succeeded')").Scan(&ledger); err != nil || ledger != 9500 {
		t.Fatal("accounting mismatch", ledger, err)
	}
}

func TestInsufficientFundsCannotProduceNegativeBalance(t *testing.T) {
	t.Parallel()
	pool, repository := setup(t, 100)
	for range 20 {
		if err := platform.Receive(t.Context(), pool, event(t, "1", 10)); err != nil {
			t.Fatal(err)
		}
	}
	drain(t, pool, repository)
	checkBalance(t, repository, 0)
	if testutil.Count(t, pool, "SELECT count(*) FROM payments WHERE result='succeeded'") != 10 || testutil.Count(t, pool, "SELECT count(*) FROM payments WHERE reason='insufficient_funds'") != 10 {
		t.Fatal("overspent balance")
	}
	if testutil.Count(t, pool, "SELECT count(*) FROM outbox") != 20 {
		t.Fatal("missing results")
	}
}

func TestPaymentRollbackIncludesBalanceInboxAndOutbox(t *testing.T) {
	t.Parallel()
	pool, repository := setup(t, 1000)
	if _, err := pool.Exec(t.Context(), `CREATE FUNCTION refuse_event() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'injected outage'; END $$; CREATE TRIGGER refuse_event BEFORE INSERT ON outbox FOR EACH ROW EXECUTE FUNCTION refuse_event();`); err != nil {
		t.Fatal(err)
	}
	if err := platform.Receive(t.Context(), pool, event(t, "1", 100)); err != nil {
		t.Fatal(err)
	}
	if _, err := platform.ProcessInbox(t.Context(), pool, contract.Requested, repository.Pay); err == nil {
		t.Fatal("expected storage failure")
	}
	checkBalance(t, repository, 1000)
	for _, table := range []string{"payments", "outbox"} {
		if testutil.Count(t, pool, "SELECT count(*) FROM "+table) != 0 {
			t.Fatal("partial commit", table)
		}
	}
	if testutil.Count(t, pool, "SELECT count(*) FROM inbox WHERE processed_at IS NULL") != 1 {
		t.Fatal("inbox lost")
	}
	if _, err := pool.Exec(t.Context(), "DROP TRIGGER refuse_event ON outbox"); err != nil {
		t.Fatal(err)
	}
	drain(t, pool, repository)
	checkBalance(t, repository, 900)
}

func TestRejectedInboxRollsBackHandlerChanges(t *testing.T) {
	t.Parallel()
	pool, _ := setup(t, 1000)
	if err := platform.Receive(t.Context(), pool, event(t, "1", 100)); err != nil {
		t.Fatal(err)
	}
	_, err := platform.ProcessInbox(t.Context(), pool, contract.Requested, func(ctx context.Context, tx pgx.Tx, _ contract.Event) error {
		if _, err := tx.Exec(ctx, "UPDATE accounts SET balance=0"); err != nil {
			return err
		}
		return value.ErrConflict
	})
	if err != nil {
		t.Fatal(err)
	}
	if testutil.Count(t, pool, "SELECT count(*) FROM accounts WHERE balance=1000") != 1 || testutil.Count(t, pool, "SELECT count(*) FROM inbox WHERE rejected_at IS NOT NULL") != 1 {
		t.Fatal("failed handler committed changes")
	}
}

func TestFailedPaymentStaysFailedAfterAccountCreation(t *testing.T) {
	t.Parallel()
	pool := testutil.DB(t, "payments", adapters.Schema)
	repository := adapters.NewRepository(pool)
	request := event(t, "1", 100)
	if err := platform.Receive(t.Context(), pool, request); err != nil {
		t.Fatal(err)
	}
	drain(t, pool, repository)
	if testutil.Count(t, pool, "SELECT count(*) FROM payments WHERE reason='account_not_found'") != 1 {
		t.Fatal("missing failure")
	}
	if _, _, err := repository.Create(t.Context(), testutil.User(t, "1")); err != nil {
		t.Fatal(err)
	}
	if _, _, err := repository.Deposit(t.Context(), testutil.User(t, "1"), testutil.Amount(t, 1000), testutil.Key(t, "k")); err != nil {
		t.Fatal(err)
	}
	request.MessageID = value.NewID().String()
	if err := platform.Receive(t.Context(), pool, request); err != nil {
		t.Fatal(err)
	}
	drain(t, pool, repository)
	checkBalance(t, repository, 1000)
	if testutil.Count(t, pool, "SELECT count(*) FROM outbox") != 1 {
		t.Fatal("failure changed after replay")
	}
}

func TestTopupsAreIdempotentAndBounded(t *testing.T) {
	t.Parallel()
	_, repository := setup(t, 0)
	user := testutil.User(t, "1")
	amount := testutil.Amount(t, 100)
	key := testutil.Key(t, "same")
	concurrent(t, 20, func(_ int) error { _, _, err := repository.Deposit(t.Context(), user, amount, key); return err })
	checkBalance(t, repository, 100)
	if _, _, err := repository.Deposit(t.Context(), user, testutil.Amount(t, 101), key); !errors.Is(err, value.ErrConflict) {
		t.Fatal(err)
	}
	if _, _, err := repository.Deposit(t.Context(), user, testutil.Amount(t, value.MaxMoney), testutil.Key(t, "overflow")); !errors.Is(err, value.ErrInvalid) {
		t.Fatal(err)
	}
	if _, _, err := repository.Deposit(t.Context(), testutil.User(t, "2"), amount, key); !errors.Is(err, value.ErrNotFound) {
		t.Fatal(err)
	}
	if _, err := repository.Get(t.Context(), testutil.User(t, "2")); !errors.Is(err, value.ErrNotFound) {
		t.Fatal(err)
	}
	if _, created, err := repository.Create(t.Context(), user); err != nil || created {
		t.Fatal("duplicate account", err)
	}
	checkBalance(t, repository, 100)
}

func TestPaymentsHTTPValidationAndReplay(t *testing.T) {
	t.Parallel()
	pool := testutil.DB(t, "payments", adapters.Schema)
	repository := adapters.NewRepository(pool)
	mux := http.NewServeMux()
	adapters.Routes(mux, application.NewService(repository))
	platform.Health(mux, pool, platform.NewMetrics(pool, true))
	handler := platform.HTTP(mux, platform.NewMetrics(nil, false))
	for _, check := range []struct {
		method, path, body, user, key string
		status                        int
	}{
		{"POST", "/accounts", "", "", "", 400}, {"POST", "/accounts", "", "1", "", 201}, {"POST", "/accounts", "", "1", "", 200},
		{"GET", "/accounts/balance", "", "1", "", 200}, {"GET", "/accounts/balance", "", "2", "", 404}, {"GET", "/accounts/balance", "", "", "", 400},
		{"POST", "/accounts/topups", `{"amount":100}`, "1", "", 400}, {"POST", "/accounts/topups", `{"amount":100}`, "", "k", 400},
		{"POST", "/accounts/topups", `{"amount":0}`, "1", "k", 400}, {"POST", "/accounts/topups", `{"amount":1.5}`, "1", "k", 400},
		{"POST", "/accounts/topups", `{"amount":100,"extra":1}`, "1", "k", 400}, {"POST", "/accounts/topups", `{"amount":100}`, "2", "k", 404},
		{"POST", "/accounts/topups", `{"amount":100}`, "1", "k", 200}, {"POST", "/accounts/topups", `{"amount":100}`, "1", "k", 200},
		{"POST", "/accounts/topups", `{"amount":101}`, "1", "k", 409}, {"GET", "/healthz", "", "", "", 200}, {"GET", "/readyz", "", "", "", 200}, {"GET", "/metrics", "", "", "", 200},
	} {
		r := httptest.NewRequest(check.method, check.path, strings.NewReader(check.body))
		r.Header.Set("X-User-ID", check.user)
		r.Header.Set("Idempotency-Key", check.key)
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		if w.Code != check.status {
			t.Fatalf("%s %s: %d %s", check.method, check.path, w.Code, w.Body)
		}
	}
	checkBalance(t, repository, 100)
}
