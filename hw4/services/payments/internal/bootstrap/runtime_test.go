package bootstrap_test

import (
	"net/http"
	"net/url"
	"testing"
	"time"

	"github.com/dushparra/kpo-2026/hw4/internal/testutil"
	"github.com/dushparra/kpo-2026/hw4/services/payments/internal/adapters"
	"github.com/dushparra/kpo-2026/hw4/services/payments/internal/bootstrap"
)

func TestCompositionRootServesAccountsWithoutBroker(t *testing.T) {
	pool := testutil.DB(t, "payments", adapters.Schema)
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
	r, err := http.NewRequestWithContext(t.Context(), "POST", base+"/accounts", nil)
	if err != nil {
		t.Fatal(err)
	}
	r.Header.Set("X-User-ID", "1")
	client := &http.Client{Timeout: time.Second}
	response, err := client.Do(r)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	if response.StatusCode != 201 {
		t.Fatal(response.StatusCode)
	}
	if testutil.Count(t, pool, "SELECT count(*) FROM accounts") != 1 {
		t.Fatal("account missing")
	}
}
