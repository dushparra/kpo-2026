package platform_test

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/dushparra/kpo-2026/hw4/internal/platform"
	"github.com/dushparra/kpo-2026/hw4/internal/value"
	"github.com/jackc/pgx/v5/pgconn"
)

func TestStrictJSONAndRequestMetadata(t *testing.T) {
	t.Parallel()
	for _, input := range []struct {
		body, content string
		valid         bool
	}{
		{`{"amount":1}`, "application/json", true}, {`{"amount":1}   `, "application/json; charset=utf-8", true},
		{`{"amount":1}`, "text/plain", false}, {`{"amount":1}`, "", false}, {`{`, "application/json", false},
		{`{"amount":1,"other":2}`, "application/json", false}, {`{"amount":1}{}`, "application/json", false},
	} {
		r := httptest.NewRequest("POST", "/", strings.NewReader(input.body))
		r.Header.Set("Content-Type", input.content)
		var decoded struct {
			Amount int64 `json:"amount"`
		}
		err := platform.ReadJSON(httptest.NewRecorder(), r, &decoded)
		if (err == nil) != input.valid {
			t.Fatal(input, err)
		}
	}
	metrics := platform.NewMetrics(nil, false)
	mux := http.NewServeMux()
	mux.HandleFunc("GET /orders/{id}", func(w http.ResponseWriter, r *http.Request) {
		if platform.RequestID(r.Context()) == "" {
			t.Error("missing context ID")
		}
		platform.JSON(w, 200, map[string]string{"status": "ok"})
	})
	handler := platform.HTTP(mux, metrics)
	for _, id := range []string{"request-1", "bad request", ""} {
		r := httptest.NewRequest("GET", "/orders/123", nil)
		r.Header.Set("X-Request-ID", id)
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		if w.Code != 200 || w.Header().Get("Cache-Control") != "no-store" || w.Header().Get("X-Request-ID") == "" {
			t.Fatal(w.Code, w.Header())
		}
		if id == "request-1" && w.Header().Get("X-Request-ID") != id {
			t.Fatal("request ID changed")
		}
	}
	w := httptest.NewRecorder()
	metrics.Handler().ServeHTTP(w, httptest.NewRequest("GET", "/metrics", nil))
	if !strings.Contains(w.Body.String(), `route="GET /orders/{id}"`) {
		t.Fatal("unbounded or missing route label", w.Body)
	}
}
func TestErrorsAreMappedWithoutLeakingInternalDetails(t *testing.T) {
	t.Parallel()
	for _, input := range []struct {
		err    error
		status int
	}{{value.ErrInvalid, 400}, {value.ErrNotFound, 404}, {value.ErrConflict, 409}, {context.DeadlineExceeded, 504}, {&net.OpError{Op: "dial", Net: "tcp", Err: errors.New("private address")}, 503}, {errors.New("private SQL"), 500}, {&http.MaxBytesError{Limit: 10}, 413}, {&pgconn.PgError{Code: "57P01"}, 503}, {&pgconn.PgError{Code: "23505"}, 500}} {
		w := httptest.NewRecorder()
		platform.Error(w, httptest.NewRequest("GET", "/", nil), input.err)
		if w.Code != input.status || strings.Contains(w.Body.String(), "private") {
			t.Fatal(w.Code, w.Body)
		}
	}
}
func TestLoopAndServerStopWithTheirWorkers(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithCancel(t.Context())
	called := make(chan struct{}, 1)
	go platform.Loop(ctx, "test", func(context.Context) (bool, error) {
		select {
		case called <- struct{}{}:
		default:
		}
		return false, errors.New("temporary")
	})
	select {
	case <-called:
	case <-time.After(time.Second):
		t.Fatal("worker not started")
	}
	cancel()
	if platform.Pause(ctx, time.Hour) {
		t.Fatal("cancelled pause")
	}
	if !platform.Pause(t.Context(), time.Millisecond) {
		t.Fatal("pause")
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	address := listener.Addr().String()
	listener.Close()
	ctx, stop := context.WithCancel(t.Context())
	done := make(chan error, 1)
	workerStopped := make(chan struct{})
	go func() {
		done <- platform.Serve(ctx, address, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("ready")) }), func(ctx context.Context) { <-ctx.Done(); close(workerStopped) })
	}()
	client := &http.Client{Timeout: 100 * time.Millisecond}
	deadline := time.Now().Add(2 * time.Second)
	for {
		response, err := client.Get("http://" + address)
		if err == nil {
			body, _ := io.ReadAll(response.Body)
			response.Body.Close()
			if string(body) != "ready" {
				t.Fatal(string(body))
			}
			break
		}
		if time.Now().After(deadline) {
			stop()
			t.Fatal(err)
		}
		time.Sleep(10 * time.Millisecond)
	}
	stop()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("server did not stop")
	}
	select {
	case <-workerStopped:
	default:
		t.Fatal("worker outlived server")
	}
}
func TestInvalidDatabaseConfigurationAndEnvironment(t *testing.T) {
	if _, err := platform.OpenDB(t.Context(), "://invalid"); err == nil {
		t.Fatal("accepted URL")
	}
	t.Setenv("HW4_TEST_OPTION", "configured")
	if platform.Env("HW4_TEST_OPTION", "fallback") != "configured" {
		t.Fatal("environment ignored")
	}
	t.Setenv("HW4_TEST_OPTION", "")
	if platform.Env("HW4_TEST_OPTION", "fallback") != "fallback" {
		t.Fatal("missing fallback")
	}
}

func TestConfigurationEscapesPasswordsAndSupportsExplicitURLs(t *testing.T) {
	t.Setenv("DATABASE_URL", "")
	t.Setenv("BROKER_URL", "")
	t.Setenv("PGPASSWORD", "p@ss:/?#")
	t.Setenv("BROKER_PASSWORD", "p@ss:/?#")
	for _, raw := range []string{platform.DatabaseURL("orders", "15433"), platform.BrokerURL()} {
		parsed, err := url.Parse(raw)
		if err != nil {
			t.Fatal(err)
		}
		password, _ := parsed.User.Password()
		if password != "p@ss:/?#" || parsed.Fragment != "" {
			t.Fatal("password changed", raw)
		}
	}
	t.Setenv("DATABASE_URL", "postgres://custom")
	t.Setenv("BROKER_URL", "amqp://custom")
	if platform.DatabaseURL("orders", "15433") != "postgres://custom" || platform.BrokerURL() != "amqp://custom" {
		t.Fatal("explicit configuration ignored")
	}
}
