package adapters_test

import (
	"context"
	"encoding/json"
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
	"github.com/dushparra/kpo-2026/hw4/services/orders/internal/adapters"
	"github.com/dushparra/kpo-2026/hw4/services/orders/internal/application"
	"github.com/dushparra/kpo-2026/hw4/services/orders/internal/domain"
)

func order(t *testing.T, user string, amount int64) domain.Order {
	t.Helper()
	result, err := domain.Create(testutil.User(t, user), testutil.Amount(t, amount), "Книга")
	if err != nil {
		t.Fatal(err)
	}
	return result
}
func TestConcurrentCreationUsesOneOrderAndOneOutbox(t *testing.T) {
	t.Parallel()
	pool := testutil.DB(t, "orders", adapters.Schema)
	repository := adapters.NewRepository(pool)
	user := testutil.User(t, "18446744073709551615")
	key := testutil.Key(t, "same-order")
	var group sync.WaitGroup
	results := make(chan domain.Order, 24)
	failures := make(chan error, 24)
	for range 24 {
		group.Go(func() {
			candidate, err := domain.Create(user, testutil.Amount(t, 100), "Книга")
			if err != nil {
				failures <- err
				return
			}
			saved, _, err := repository.Create(t.Context(), candidate, key, payment(t, candidate))
			if err != nil {
				failures <- err
				return
			}
			results <- saved
		})
	}
	group.Wait()
	close(results)
	close(failures)
	for err := range failures {
		t.Error(err)
	}
	var id string
	for saved := range results {
		if id == "" {
			id = saved.View().ID
		}
		if saved.View().ID != id {
			t.Fatal("duplicate order")
		}
	}
	if testutil.Count(t, pool, "SELECT count(*) FROM orders") != 1 || testutil.Count(t, pool, "SELECT count(*) FROM outbox") != 1 {
		t.Fatal("not atomic or not idempotent")
	}
	candidate := order(t, user.String(), 101)
	if _, _, err := repository.Create(t.Context(), candidate, key, payment(t, candidate)); !errors.Is(err, value.ErrConflict) {
		t.Fatal("key conflict", err)
	}
	list, err := repository.List(t.Context(), user)
	if err != nil || len(list) != 1 {
		t.Fatal(list, err)
	}
	snapshot := list[0].View()
	snapshot.Description = "changed"
	stored, err := repository.Get(t.Context(), user, mustID(t, id))
	if err != nil || stored.View().Description != "Книга" {
		t.Fatal("shared mutable state", err)
	}
	if _, err = repository.Get(t.Context(), testutil.User(t, "2"), mustID(t, id)); !errors.Is(err, value.ErrNotFound) {
		t.Fatal("foreign order exposed", err)
	}
	empty, err := repository.List(t.Context(), testutil.User(t, "2"))
	if err != nil || len(empty) != 0 {
		t.Fatal(empty, err)
	}
}

func TestOrderAndOutboxRollbackTogether(t *testing.T) {
	t.Parallel()
	pool := testutil.DB(t, "orders", adapters.Schema)
	repository := adapters.NewRepository(pool)
	_, err := pool.Exec(t.Context(), `CREATE FUNCTION refuse_event() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'injected outage'; END $$; CREATE TRIGGER refuse_event BEFORE INSERT ON outbox FOR EACH ROW EXECUTE FUNCTION refuse_event();`)
	if err != nil {
		t.Fatal(err)
	}
	candidate := order(t, "1", 100)
	if _, _, err = repository.Create(t.Context(), candidate, testutil.Key(t, "k"), payment(t, candidate)); err == nil {
		t.Fatal("expected storage error")
	}
	if testutil.Count(t, pool, "SELECT count(*) FROM orders") != 0 || testutil.Count(t, pool, "SELECT count(*) FROM outbox") != 0 {
		t.Fatal("partial commit")
	}
	if _, err = pool.Exec(t.Context(), "DROP TRIGGER refuse_event ON outbox"); err != nil {
		t.Fatal(err)
	}
	if _, created, err := repository.Create(t.Context(), candidate, testutil.Key(t, "k"), payment(t, candidate)); err != nil || !created {
		t.Fatal("retry", err)
	}
}

func TestResultInboxPreservesTerminalStatus(t *testing.T) {
	t.Parallel()
	pool := testutil.DB(t, "orders", adapters.Schema)
	repository := adapters.NewRepository(pool)
	candidate := order(t, "1", 100)
	saved, _, err := repository.Create(t.Context(), candidate, testutil.Key(t, "k"), payment(t, candidate))
	if err != nil {
		t.Fatal(err)
	}
	paid := payment(t, candidate).Complete(contract.Succeeded, "")
	for range 2 {
		if err = platform.Receive(t.Context(), pool, paid); err != nil {
			t.Fatal(err)
		}
		if _, err = platform.ProcessInbox(t.Context(), pool, contract.Completed, repository.Apply); err != nil {
			t.Fatal(err)
		}
	}
	conflict := paid
	conflict.MessageID = value.NewID().String()
	conflict.Result = contract.Failed
	conflict.Reason = contract.NoFunds
	if err = platform.Receive(t.Context(), pool, conflict); err != nil {
		t.Fatal(err)
	}
	if _, err = platform.ProcessInbox(t.Context(), pool, contract.Completed, repository.Apply); err != nil {
		t.Fatal(err)
	}
	stored, err := repository.Get(t.Context(), testutil.User(t, "1"), mustID(t, saved.View().ID))
	if err != nil || stored.View().Status != domain.Finished {
		t.Fatal(stored, err)
	}
	if testutil.Count(t, pool, "SELECT count(*) FROM inbox WHERE rejected_at IS NOT NULL") != 1 {
		t.Fatal("conflicting result was not retained")
	}
	foreign := paid
	foreign.MessageID = value.NewID().String()
	foreign.OrderID = value.NewID().String()
	if err = platform.Receive(t.Context(), pool, foreign); err != nil {
		t.Fatal(err)
	}
	if _, err = platform.ProcessInbox(t.Context(), pool, contract.Completed, repository.Apply); err != nil {
		t.Fatal(err)
	}
}

func TestOrderHTTPValidatesRequestsAndDocumentsLocation(t *testing.T) {
	t.Parallel()
	pool := testutil.DB(t, "orders", adapters.Schema)
	service := application.NewService(adapters.NewRepository(pool))
	mux := http.NewServeMux()
	adapters.Routes(mux, service)
	handler := platform.HTTP(mux, platform.NewMetrics(pool, false))
	for _, input := range []struct {
		body, user, key string
		status          int
	}{
		{`{"amount":100,"description":"Книга"}`, "", "k", 400}, {`{"amount":100,"description":"Книга"}`, "1", "", 400},
		{`{"amount":0,"description":"Книга"}`, "1", "k", 400}, {`{"amount":1.5,"description":"Книга"}`, "1", "k", 400},
		{`{"amount":100,"description":" "}`, "1", "k", 400}, {`{"amount":100,"description":"Книга","extra":1}`, "1", "k", 400},
		{`{"amount":100,"description":"Книга"} {}`, "1", "k", 400}, {`{"amount":100,"description":"` + strings.Repeat("a", 17000) + `"}`, "1", "k", 413},
	} {
		response := request(handler, "POST", "/orders", input.body, input.user, input.key)
		if response.Code != input.status {
			t.Fatalf("%d %s", response.Code, response.Body)
		}
	}
	response := request(handler, "POST", "/orders", `{"amount":100,"description":"Книга"}`, "1", "k")
	if response.Code != 201 {
		t.Fatal(response.Code, response.Body)
	}
	var created domain.View
	if err := json.Unmarshal(response.Body.Bytes(), &created); err != nil {
		t.Fatal(err)
	}
	if response.Header().Get("Location") != "/orders/"+created.ID {
		t.Fatal("location")
	}
	for _, check := range []struct {
		method, path, body, user, key string
		status                        int
	}{
		{"POST", "/orders", `{"amount":100,"description":"Книга"}`, "1", "k", 200},
		{"POST", "/orders", `{"amount":101,"description":"Книга"}`, "1", "k", 409},
		{"GET", "/orders/" + created.ID, "", "1", "", 200}, {"GET", "/orders/" + created.ID, "", "2", "", 404},
		{"GET", "/orders/not-an-id", "", "1", "", 400}, {"GET", "/orders", "", "1", "", 200}, {"GET", "/orders", "", "0", "", 400},
	} {
		response := request(handler, check.method, check.path, check.body, check.user, check.key)
		if response.Code != check.status {
			t.Fatalf("%s %s: %d %s", check.method, check.path, response.Code, response.Body)
		}
	}
	if testutil.Count(t, pool, "SELECT count(*) FROM orders") != 1 {
		t.Fatal("invalid requests changed state")
	}
}

func request(handler http.Handler, method, path, body, user, key string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("X-User-ID", user)
	r.Header.Set("Idempotency-Key", key)
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, r)
	return w
}
func mustID(t *testing.T, text string) value.ID {
	t.Helper()
	id, err := value.ParseID(text)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

type recordingPublisher struct {
	err    error
	events []contract.Event
}

func (publisher *recordingPublisher) Publish(_ context.Context, event contract.Event) error {
	publisher.events = append(publisher.events, event)
	return publisher.err
}
func TestRelayRetainsFailedPublicationAndRetries(t *testing.T) {
	t.Parallel()
	pool := testutil.DB(t, "orders", adapters.Schema)
	repository := adapters.NewRepository(pool)
	candidate := order(t, "1", 100)
	if _, _, err := repository.Create(t.Context(), candidate, testutil.Key(t, "k"), payment(t, candidate)); err != nil {
		t.Fatal(err)
	}
	publisher := &recordingPublisher{err: fmt.Errorf("lost publisher confirmation")}
	if _, err := platform.RelayOnce(t.Context(), pool, publisher); err == nil {
		t.Fatal("expected publication failure")
	}
	if testutil.Count(t, pool, "SELECT count(*) FROM outbox WHERE published_at IS NULL AND attempts=1 AND last_error<>''") != 1 {
		t.Fatal("lost outbox")
	}
	if worked, err := platform.RelayOnce(t.Context(), pool, publisher); worked || err != nil {
		t.Fatal("backoff ignored", err)
	}
	if _, err := pool.Exec(t.Context(), "UPDATE outbox SET next_attempt_at=now()"); err != nil {
		t.Fatal(err)
	}
	publisher.err = nil
	if worked, err := platform.RelayOnce(t.Context(), pool, publisher); !worked || err != nil {
		t.Fatal(worked, err)
	}
	if len(publisher.events) != 2 || publisher.events[0].MessageID != publisher.events[1].MessageID {
		t.Fatal("unstable message ID")
	}
	if testutil.Count(t, pool, "SELECT count(*) FROM outbox WHERE published_at IS NOT NULL AND attempts=2") != 1 {
		t.Fatal("not marked published")
	}
}

func payment(t *testing.T, order domain.Order) contract.Event {
	t.Helper()
	view := order.View()
	return contract.Request(order.ID(), testutil.User(t, view.UserID), testutil.Amount(t, view.Amount), "r")
}
