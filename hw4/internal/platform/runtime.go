package platform

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"sync"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

func Env(name, fallback string) string {
	if text := os.Getenv(name); text != "" {
		return text
	}
	return fallback
}

func DatabaseURL(database, port string) string {
	if explicit := os.Getenv("DATABASE_URL"); explicit != "" {
		return explicit
	}
	address := url.URL{
		Scheme:   "postgres",
		User:     url.UserPassword(Env("PGUSER", "market"), Env("PGPASSWORD", "market")),
		Host:     net.JoinHostPort(Env("PGHOST", "localhost"), Env("PGPORT", port)),
		Path:     "/" + Env("PGDATABASE", database),
		RawQuery: "sslmode=" + url.QueryEscape(Env("PGSSLMODE", "disable")),
	}
	return address.String()
}

func BrokerURL() string {
	if explicit := os.Getenv("BROKER_URL"); explicit != "" {
		return explicit
	}
	address := url.URL{
		Scheme: "amqp",
		User:   url.UserPassword(Env("BROKER_USER", "market"), Env("BROKER_PASSWORD", "market")),
		Host:   net.JoinHostPort(Env("BROKER_HOST", "localhost"), Env("BROKER_PORT", "15673")),
		Path:   "/",
	}
	return address.String()
}

func Main(name string, run func(context.Context) error) {
	slog.SetDefault(slog.New(slog.NewJSONHandler(os.Stdout, nil)).With("service", name))
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := run(ctx); err != nil {
		slog.Error("service stopped", "error", err)
		os.Exit(1)
	}
}

// Loop повторяет восстанавливаемые операции. После ошибки действует задержка.
func Loop(ctx context.Context, name string, step func(context.Context) (bool, error)) {
	for ctx.Err() == nil {
		operation, cancel := context.WithTimeout(ctx, 10*time.Second)
		work, err := step(operation)
		cancel()
		if err != nil && ctx.Err() == nil {
			slog.Error("background operation", "worker", name, "error", err)
		}
		if work && err == nil {
			continue
		}
		delay := 200 * time.Millisecond
		if err != nil {
			delay = time.Second
		}
		if !Pause(ctx, delay) {
			return
		}
	}
}
func Pause(ctx context.Context, delay time.Duration) bool {
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}

func Serve(ctx context.Context, address string, handler http.Handler, workers ...func(context.Context)) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	var group sync.WaitGroup
	for _, worker := range workers {
		group.Go(func() { worker(ctx) })
	}
	server := &http.Server{Addr: address, Handler: handler, ReadHeaderTimeout: 3 * time.Second, ReadTimeout: 15 * time.Second, WriteTimeout: 15 * time.Second, IdleTimeout: 45 * time.Second}
	result := make(chan error, 1)
	go func() { result <- server.ListenAndServe() }()
	slog.Info("listening", "address", address)
	var err error
	select {
	case err = <-result:
	case <-ctx.Done():
	}
	cancel()
	shutdown, stop := context.WithTimeout(context.Background(), 10*time.Second)
	defer stop()
	shutdownErr := server.Shutdown(shutdown)
	group.Wait()
	if errors.Is(err, http.ErrServerClosed) {
		err = nil
	}
	return errors.Join(err, shutdownErr)
}

func Health(mux *http.ServeMux, pool *pgxpool.Pool, metrics *Metrics) {
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) { JSON(w, 200, map[string]string{"status": "ok"}) })
	mux.HandleFunc("GET /readyz", func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), time.Second)
		defer cancel()
		if err := pool.Ping(ctx); err != nil {
			JSON(w, 503, map[string]string{"status": "unavailable"})
			return
		}
		JSON(w, 200, map[string]string{"status": "ready"})
	})
	mux.Handle("GET /metrics", metrics.Handler())
}
