package e2e_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

type apiClient struct {
	base, user string
	client     *http.Client
}
type orderView struct {
	ID     string `json:"id"`
	Status string `json:"status"`
	Reason string `json:"reason"`
}

func client(t *testing.T) *apiClient {
	t.Helper()
	if os.Getenv("HW4_E2E") != "1" && os.Getenv("HW4_RECOVERY") != "1" {
		t.Skip("задайте HW4_E2E=1 для проверки запущенной системы")
	}
	base := os.Getenv("TEST_GATEWAY_URL")
	if base == "" {
		base = "http://localhost:8090"
	}
	return &apiClient{base: base, user: strconv.FormatInt(time.Now().UnixNano(), 10), client: &http.Client{Timeout: 4 * time.Second}}
}
func (api *apiClient) request(t *testing.T, method, path, key string, body any, status int) []byte {
	t.Helper()
	var input []byte
	var err error
	if body != nil {
		input, err = json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
	}
	r, err := http.NewRequestWithContext(t.Context(), method, api.base+path, bytes.NewReader(input))
	if err != nil {
		t.Fatal(err)
	}
	r.Header.Set("X-User-ID", api.user)
	r.Header.Set("Idempotency-Key", key)
	r.Header.Set("Content-Type", "application/json")
	response, err := api.client.Do(r)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	data, err := io.ReadAll(response.Body)
	if err != nil {
		t.Fatal(err)
	}
	if response.StatusCode != status {
		t.Fatalf("%s %s: got %d want %d %s", method, path, response.StatusCode, status, data)
	}
	if response.Header.Get("X-Request-ID") == "" {
		t.Fatal("missing request ID")
	}
	return data
}
func (api *apiClient) create(t *testing.T, key string, amount int64) orderView {
	t.Helper()
	data := api.request(t, "POST", "/orders", key, map[string]any{"amount": amount, "description": "Книга"}, 201)
	var order orderView
	if err := json.Unmarshal(data, &order); err != nil {
		t.Fatal(err)
	}
	if order.Status != "NEW" || order.ID == "" {
		t.Fatal("creation did not return NEW", string(data))
	}
	return order
}
func (api *apiClient) await(t *testing.T, id, status string) orderView {
	t.Helper()
	deadline := time.Now().Add(40 * time.Second)
	for {
		var order orderView
		data := api.request(t, "GET", "/orders/"+id, "", nil, 200)
		if err := json.Unmarshal(data, &order); err != nil {
			t.Fatal(err)
		}
		if order.Status == status {
			return order
		}
		if order.Status != "NEW" || time.Now().After(deadline) {
			t.Fatalf("order %s: %s want %s", id, order.Status, status)
		}
		time.Sleep(100 * time.Millisecond)
	}
}
func (api *apiClient) balance(t *testing.T) int64 {
	t.Helper()
	var view struct {
		Balance int64 `json:"balance"`
	}
	if err := json.Unmarshal(api.request(t, "GET", "/accounts/balance", "", nil, 200), &view); err != nil {
		t.Fatal(err)
	}
	return view.Balance
}
func TestEndToEndSuccessFailureAndIsolation(t *testing.T) {
	api := client(t)
	api.request(t, "POST", "/accounts", "", nil, 201)
	api.request(t, "POST", "/accounts", "", nil, 200)
	api.request(t, "POST", "/accounts/topups", "deposit", map[string]int64{"amount": 1500}, 200)
	api.request(t, "POST", "/accounts/topups", "deposit", map[string]int64{"amount": 1500}, 200)
	paid := api.create(t, "paid", 1000)
	api.await(t, paid.ID, "FINISHED")
	if got := api.balance(t); got != 500 {
		t.Fatal("balance", got)
	}
	replay := api.request(t, "POST", "/orders", "paid", map[string]any{"amount": 1000, "description": "Книга"}, 200)
	var existing orderView
	if err := json.Unmarshal(replay, &existing); err != nil || existing.ID != paid.ID {
		t.Fatal("duplicate HTTP order", err)
	}
	failed := api.create(t, "failed", 501)
	result := api.await(t, failed.ID, "CANCELLED")
	if result.Reason != "insufficient_funds" {
		t.Fatal(result)
	}
	if api.balance(t) != 500 {
		t.Fatal("failed payment changed balance")
	}
	api.request(t, "POST", "/orders", "paid", map[string]any{"amount": 1001, "description": "Книга"}, 409)
	var orders []orderView
	if err := json.Unmarshal(api.request(t, "GET", "/orders", "", nil, 200), &orders); err != nil || len(orders) != 2 {
		t.Fatal("list", err, len(orders))
	}
	api.user = strconv.FormatInt(time.Now().UnixNano(), 10)
	api.request(t, "GET", "/orders/"+paid.ID, "", nil, 404)
	missing := api.create(t, "no-account", 100)
	result = api.await(t, missing.ID, "CANCELLED")
	if result.Reason != "account_not_found" {
		t.Fatal(result)
	}
	api.request(t, "GET", "/accounts/balance", "", nil, 404)
}

func TestEndToEndConcurrentOrdersAndTopups(t *testing.T) {
	api := client(t)
	api.request(t, "POST", "/accounts", "", nil, 201)
	api.request(t, "POST", "/accounts/topups", "initial", map[string]int64{"amount": 100000}, 200)
	type result struct {
		orderID string
		created bool
		err     error
	}
	results := make(chan result, 40)
	var workers sync.WaitGroup
	for i := range 40 {
		workers.Go(func() {
			path, key, body := "/accounts/topups", fmt.Sprintf("topup-%d", i), `{"amount":25}`
			isOrder := i >= 20
			if isOrder {
				path, key, body = "/orders", "same-order", `{"amount":5000,"description":"Параллельная покупка"}`
			}
			request, err := http.NewRequestWithContext(t.Context(), http.MethodPost, api.base+path, strings.NewReader(body))
			if err != nil {
				results <- result{err: err}
				return
			}
			request.Header.Set("X-User-ID", api.user)
			request.Header.Set("Content-Type", "application/json")
			request.Header.Set("Idempotency-Key", key)
			response, err := api.client.Do(request)
			if err != nil {
				results <- result{err: err}
				return
			}
			defer response.Body.Close()
			data, err := io.ReadAll(response.Body)
			if err != nil {
				results <- result{err: err}
				return
			}
			if response.StatusCode != 200 && !(isOrder && response.StatusCode == 201) {
				results <- result{err: fmt.Errorf("%s: %d %s", path, response.StatusCode, data)}
				return
			}
			if !isOrder {
				results <- result{}
				return
			}
			var order orderView
			if err = json.Unmarshal(data, &order); err != nil {
				results <- result{err: err}
				return
			}
			results <- result{orderID: order.ID, created: response.StatusCode == 201}
		})
	}
	workers.Wait()
	close(results)
	id, created, orderResponses := "", 0, 0
	for result := range results {
		if result.err != nil {
			t.Error(result.err)
			continue
		}
		if result.orderID == "" {
			continue
		}
		orderResponses++
		if id == "" {
			id = result.orderID
		}
		if result.orderID != id {
			t.Error("same key created different orders")
		}
		if result.created {
			created++
		}
	}
	if t.Failed() {
		return
	}
	if created != 1 || orderResponses != 20 {
		t.Fatalf("created=%d responses=%d", created, orderResponses)
	}
	api.await(t, id, "FINISHED")
	if got := api.balance(t); got != 95500 {
		t.Fatalf("balance=%d want 95500", got)
	}
	var orders []orderView
	if err := json.Unmarshal(api.request(t, "GET", "/orders", "", nil, 200), &orders); err != nil || len(orders) != 1 {
		t.Fatalf("orders=%d error=%v", len(orders), err)
	}
}

func waitForQueuedPayment(t *testing.T) {
	t.Helper()
	base := os.Getenv("TEST_BROKER_MANAGEMENT_URL")
	if base == "" {
		base = "http://localhost:15674"
	}
	brokerURL := os.Getenv("TEST_BROKER_URL")
	if brokerURL == "" {
		brokerURL = "amqp://market:market@localhost:15673/"
	}
	broker, err := url.Parse(brokerURL)
	if err != nil || broker.User == nil {
		t.Fatal("invalid broker test URL")
	}
	password, _ := broker.User.Password()
	client := &http.Client{Timeout: 3 * time.Second}
	deadline := time.Now().Add(20 * time.Second)
	for time.Now().Before(deadline) {
		request, err := http.NewRequestWithContext(t.Context(), http.MethodGet, base+"/api/queues/%2F/vyshmarket.payment.requests", nil)
		if err != nil {
			t.Fatal(err)
		}
		request.SetBasicAuth(broker.User.Username(), password)
		response, err := client.Do(request)
		if err == nil {
			var queue struct {
				Ready int `json:"messages_ready"`
			}
			decodeErr := json.NewDecoder(response.Body).Decode(&queue)
			response.Body.Close()
			if response.StatusCode == 200 && decodeErr == nil && queue.Ready > 0 {
				return
			}
		}
		time.Sleep(200 * time.Millisecond)
	}
	t.Fatal("payment message was not retained in RabbitMQ")
}

// TestRecovery останавливает только контейнеры проекта vyshmarket.
func TestRecovery(t *testing.T) {
	if os.Getenv("HW4_RECOVERY") != "1" {
		t.Skip("задайте HW4_RECOVERY=1 для проверки остановок и перезапуска")
	}
	api := client(t)
	compose := func(args ...string) {
		t.Helper()
		cmd := exec.CommandContext(t.Context(), "docker", append([]string{"compose"}, args...)...)
		cmd.Dir = ".."
		if output, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("docker compose %v: %v\n%s", args, err, output)
		}
	}
	// Cleanup возвращает сервисы в рабочее состояние и при неуспешной проверке.
	t.Cleanup(func() {
		cmd := exec.Command("docker", "compose", "up", "-d", "--wait")
		cmd.Dir = ".."
		if output, err := cmd.CombinedOutput(); err != nil {
			t.Errorf("restore services: %v %s", err, output)
		}
	})
	api.request(t, "POST", "/accounts", "", nil, 201)
	api.request(t, "POST", "/accounts/topups", "initial", map[string]int64{"amount": 1000}, 200)
	compose("stop", "rabbitmq")
	queued := api.create(t, "broker-down", 100)
	api.request(t, "POST", "/accounts/topups", "during-outage", map[string]int64{"amount": 100}, 200)
	api.request(t, "GET", "/orders/"+queued.ID, "", nil, 200)
	compose("up", "-d", "--wait", "rabbitmq")
	api.await(t, queued.ID, "FINISHED")
	if api.balance(t) != 1000 {
		t.Fatal("broker recovery accounting")
	}
	compose("stop", "payments")
	waiting := api.create(t, "consumer-down", 100)
	api.request(t, "GET", "/accounts/balance", "", nil, 503)
	waitForQueuedPayment(t)
	compose("up", "-d", "--force-recreate", "--wait", "rabbitmq")
	waitForQueuedPayment(t)
	compose("up", "-d", "--wait", "payments")
	api.await(t, waiting.ID, "FINISHED")
	if api.balance(t) != 900 {
		t.Fatal("consumer recovery accounting")
	}
	compose("stop", "gateway", "orders", "payments", "rabbitmq", "orders-db", "payments-db")
	compose("up", "-d", "--wait")
	api.await(t, queued.ID, "FINISHED")
	api.await(t, waiting.ID, "FINISHED")
	if api.balance(t) != 900 {
		t.Fatal("restart lost account")
	}
	api.request(t, "POST", "/accounts/topups", "initial", map[string]int64{"amount": 1000}, 200)
	api.request(t, "POST", "/orders", "broker-down", map[string]any{"amount": 100, "description": "Книга"}, 200)
	if api.balance(t) != 900 {
		t.Fatal("restart lost idempotency")
	}
	t.Logf("broker outage, consumer outage, durable queue across broker recreation and full restart verified for user %s", api.user)
}
