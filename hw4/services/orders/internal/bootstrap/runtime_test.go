package bootstrap_test

import (
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/dushparra/kpo-2026/hw4/internal/testutil"
	"github.com/dushparra/kpo-2026/hw4/services/orders/internal/adapters"
	"github.com/dushparra/kpo-2026/hw4/services/orders/internal/bootstrap"
)

func TestCompositionRootWorksWhileBrokerIsOffline(t *testing.T) {
	pool := testutil.DB(t, "orders", adapters.Schema)
	dsn, err := url.Parse(pool.Config().ConnString())
	if err != nil {
		t.Fatal(err)
	}
	query := dsn.Query()
	query.Set("search_path", pool.Config().ConnConfig.RuntimeParams["search_path"])
	dsn.RawQuery = query.Encode()
	t.Setenv("DATABASE_URL", dsn.String())
	t.Setenv("BROKER_URL", "amqp://market:market@127.0.0.1:1/")
	base := testutil.Server(t, bootstrap.Run)
	r, err := http.NewRequestWithContext(t.Context(), "POST", base+"/orders", strings.NewReader(`{"amount":100,"description":"Книга"}`))
	if err != nil {
		t.Fatal(err)
	}
	r.Header.Set("X-User-ID", "1")
	r.Header.Set("Idempotency-Key", "k")
	r.Header.Set("Content-Type", "application/json")
	client := &http.Client{Timeout: time.Second}
	response, err := client.Do(r)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	data, _ := io.ReadAll(response.Body)
	if response.StatusCode != 201 || !strings.Contains(string(data), `"status":"NEW"`) {
		t.Fatal(response.StatusCode, string(data))
	}
	if testutil.Count(t, pool, "SELECT count(*) FROM outbox WHERE published_at IS NULL") != 1 {
		t.Fatal("lost order during broker outage")
	}
}
