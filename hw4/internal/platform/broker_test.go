package platform_test

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/dushparra/kpo-2026/hw4/internal/contract"
	"github.com/dushparra/kpo-2026/hw4/internal/platform"
	"github.com/dushparra/kpo-2026/hw4/internal/testutil"
	"github.com/dushparra/kpo-2026/hw4/internal/value"
	amqp "github.com/rabbitmq/amqp091-go"
)

func TestRealBrokerConfirmsInboxDeduplicationAndDeadLetters(t *testing.T) {
	t.Parallel()
	pool := testutil.DB(t, "orders", "")
	broker, err := url.Parse(platform.Env("TEST_BROKER_URL", "amqp://market:market@localhost:15673/"))
	if err != nil {
		t.Fatal(err)
	}
	management := platform.Env("TEST_BROKER_MANAGEMENT_URL", "http://localhost:15674")
	vhost := "test_" + value.NewID().String()
	username := broker.User.Username()
	password, _ := broker.User.Password()
	admin := func(method, path, body string) error {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		r, err := http.NewRequestWithContext(ctx, method, management+path, strings.NewReader(body))
		if err != nil {
			return err
		}
		r.SetBasicAuth(username, password)
		r.Header.Set("Content-Type", "application/json")
		client := &http.Client{Timeout: 3 * time.Second}
		response, err := client.Do(r)
		if err != nil {
			return err
		}
		defer response.Body.Close()
		if response.StatusCode >= 300 {
			data, _ := io.ReadAll(response.Body)
			return fmt.Errorf("management %s: %d %s", method, response.StatusCode, data)
		}
		return nil
	}
	if err = admin("PUT", "/api/vhosts/"+vhost, `{}`); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := admin("DELETE", "/api/vhosts/"+vhost, ""); err != nil {
			t.Error(err)
		}
	})
	if err = admin("PUT", "/api/permissions/"+vhost+"/"+url.PathEscape(username), `{"configure":".*","write":".*","read":".*"}`); err != nil {
		t.Fatal(err)
	}
	broker.Path = "/" + vhost
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() {
		platform.RunBroker(ctx, pool, broker.String(), contract.Requested, contract.RequestsQueue)
		close(done)
	}()
	t.Cleanup(func() {
		cancel()
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			t.Error("broker worker did not stop")
		}
	})
	event := contract.Request(value.NewID(), testutil.User(t, "1"), testutil.Amount(t, 100), "request")
	tx, err := pool.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if err = platform.Enqueue(t.Context(), tx, event); err != nil {
		t.Fatal(err)
	}
	if err = tx.Commit(t.Context()); err != nil {
		t.Fatal(err)
	}
	waitFor(t, func() bool {
		return testutil.Count(t, pool, "SELECT count(*) FROM inbox") == 1 && testutil.Count(t, pool, "SELECT count(*) FROM outbox WHERE published_at IS NOT NULL") == 1
	})
	connection, err := amqp.Dial(broker.String())
	if err != nil {
		t.Fatal(err)
	}
	defer connection.Close()
	channel, err := connection.Channel()
	if err != nil {
		t.Fatal(err)
	}
	defer channel.Close()
	body, _ := json.Marshal(event)
	for _, payload := range [][]byte{body, body, []byte(`{"broken":true}`)} {
		if err = channel.PublishWithContext(t.Context(), "", contract.RequestsQueue, false, false, amqp.Publishing{Body: payload, DeliveryMode: amqp.Persistent}); err != nil {
			t.Fatal(err)
		}
	}
	waitFor(t, func() bool {
		queue, err := channel.QueueInspect(contract.RequestsQueue + ".dead")
		return err == nil && queue.Messages == 1
	})
	if testutil.Count(t, pool, "SELECT count(*) FROM inbox") != 1 {
		t.Fatal("broker duplicate bypassed Inbox")
	}
	// Потерянная отметка публикации воспроизводит повторную доставку после сбоя relay.
	if _, err = pool.Exec(t.Context(), "UPDATE outbox SET published_at=NULL,next_attempt_at=now()"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, func() bool {
		return testutil.Count(t, pool, "SELECT count(*) FROM outbox WHERE attempts>=2 AND published_at IS NOT NULL") == 1
	})
	if testutil.Count(t, pool, "SELECT count(*) FROM inbox") != 1 {
		t.Fatal("outbox replay duplicated Inbox")
	}
	// Publisher confirm может прийти и для немаршрутизируемого события.
	// Потеря целевой очереди должна оставить событие в Outbox до восстановления.
	if _, err = channel.QueueDelete(contract.ResultsQueue, false, false, false); err != nil {
		t.Fatal(err)
	}
	result := event.Complete(contract.Succeeded, "")
	tx, err = pool.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if err = platform.Enqueue(t.Context(), tx, result); err != nil {
		t.Fatal(err)
	}
	if err = tx.Commit(t.Context()); err != nil {
		t.Fatal(err)
	}
	waitFor(t, func() bool {
		return testutil.Count(t, pool, "SELECT count(*) FROM outbox WHERE message_id=$1 AND published_at IS NULL AND attempts>0 AND last_error LIKE 'unroutable message:%'", result.MessageID) == 1
	})
	if _, err = channel.QueueDeclare(contract.ResultsQueue, true, false, false, false, amqp.Table{"x-dead-letter-exchange": "", "x-dead-letter-routing-key": contract.ResultsQueue + ".dead"}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, func() bool {
		return testutil.Count(t, pool, "SELECT count(*) FROM outbox WHERE message_id=$1 AND published_at IS NOT NULL", result.MessageID) == 1
	})
	queue, err := channel.QueueInspect(contract.ResultsQueue)
	if err != nil || queue.Messages != 1 {
		t.Fatalf("result was lost: messages=%d error=%v", queue.Messages, err)
	}
}
func waitFor(t *testing.T, condition func() bool) {
	t.Helper()
	deadline := time.Now().Add(12 * time.Second)
	for !condition() {
		if time.Now().After(deadline) {
			t.Fatal("condition did not become true")
		}
		time.Sleep(50 * time.Millisecond)
	}
}
