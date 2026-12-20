package bootstrap

import (
	"context"
	"net/http"

	"github.com/dushparra/kpo-2026/hw4/internal/contract"
	"github.com/dushparra/kpo-2026/hw4/internal/platform"
	"github.com/dushparra/kpo-2026/hw4/services/payments/internal/adapters"
	"github.com/dushparra/kpo-2026/hw4/services/payments/internal/application"
	"github.com/jackc/pgx/v5/pgxpool"
	"go.uber.org/dig"
)

func Run(ctx context.Context) error {
	pool, err := platform.OpenDB(ctx, platform.DatabaseURL("payments", "15434"))
	if err != nil {
		return err
	}
	defer pool.Close()
	if err = platform.Migrate(ctx, pool, adapters.Schema); err != nil {
		return err
	}
	container := dig.New()
	for _, constructor := range []any{
		func() *pgxpool.Pool { return pool },
		adapters.NewRepository,
		func(repository *adapters.Repository) *application.Service { return application.NewService(repository) },
	} {
		if err = container.Provide(constructor); err != nil {
			return err
		}
	}
	var serveErr error
	err = container.Invoke(func(repository *adapters.Repository, service *application.Service) {
		metrics := platform.NewMetrics(pool, true)
		mux := http.NewServeMux()
		adapters.Routes(mux, service)
		platform.Health(mux, pool, metrics)
		serveErr = platform.Serve(ctx, platform.Env("HTTP_ADDR", ":8092"), platform.HTTP(mux, metrics),
			func(ctx context.Context) {
				platform.RunBroker(ctx, pool, platform.BrokerURL(), contract.Requested, contract.RequestsQueue)
			},
			func(ctx context.Context) {
				platform.Loop(ctx, "payments", func(ctx context.Context) (bool, error) {
					return platform.ProcessInbox(ctx, pool, contract.Requested, repository.Pay)
				})
			},
		)
	})
	if err != nil {
		return err
	}
	return serveErr
}
