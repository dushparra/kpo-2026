package gateway

import (
	"context"
	"errors"
	"net/http"
	"net/http/httputil"
	"net/url"
	"time"

	"github.com/dushparra/kpo-2026/hw4/api"
	"github.com/dushparra/kpo-2026/hw4/internal/platform"
	"go.uber.org/dig"
)

func target(raw string) (*url.URL, error) {
	parsed, err := url.Parse(raw)
	if err != nil || parsed == nil || parsed.Host == "" || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.User != nil || parsed.RawQuery != "" || parsed.Fragment != "" || (parsed.Path != "" && parsed.Path != "/") {
		return nil, errors.New("invalid upstream URL")
	}
	return parsed, nil
}

func New(ordersURL, paymentsURL string) (http.Handler, error) {
	orders, err := target(ordersURL)
	if err != nil {
		return nil, err
	}
	payments, err := target(paymentsURL)
	if err != nil {
		return nil, err
	}
	metrics := platform.NewMetrics(nil, false)
	mux := http.NewServeMux()
	registerWeb(mux)
	for _, entry := range []struct {
		path     string
		upstream *url.URL
	}{{"/orders", orders}, {"/orders/", orders}, {"/accounts", payments}, {"/accounts/", payments}} {
		proxy := &httputil.ReverseProxy{
			Rewrite: func(r *httputil.ProxyRequest) {
				r.SetURL(entry.upstream)
				r.SetXForwarded()
				r.Out.Header.Set("X-Request-ID", platform.RequestID(r.In.Context()))
			},
			Transport: &http.Transport{Proxy: http.ProxyFromEnvironment, ResponseHeaderTimeout: 8 * time.Second, IdleConnTimeout: 60 * time.Second, MaxIdleConnsPerHost: 20},
			ErrorHandler: func(w http.ResponseWriter, r *http.Request, err error) {
				status, code := 503, "upstream_unavailable"
				if errors.Is(err, context.DeadlineExceeded) {
					status, code = 504, "upstream_timeout"
				}
				platform.JSON(w, status, platform.Problem{Code: code, Message: "Бизнес-сервис временно недоступен", RequestID: platform.RequestID(r.Context())})
			},
		}
		mux.Handle(entry.path, proxy)
	}
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) { platform.JSON(w, 200, map[string]string{"status": "ok"}) })
	mux.HandleFunc("GET /readyz", func(w http.ResponseWriter, r *http.Request) {
		client := &http.Client{Timeout: time.Second}
		for _, upstream := range []*url.URL{orders, payments} {
			request, err := http.NewRequestWithContext(r.Context(), http.MethodGet, upstream.String()+"/readyz", nil)
			if err != nil {
				platform.JSON(w, 503, map[string]string{"status": "unavailable"})
				return
			}
			response, err := client.Do(request)
			if err != nil {
				platform.JSON(w, 503, map[string]string{"status": "unavailable"})
				return
			}
			response.Body.Close()
			if response.StatusCode != 200 {
				platform.JSON(w, 503, map[string]string{"status": "unavailable"})
				return
			}
		}
		platform.JSON(w, 200, map[string]string{"status": "ready"})
	})
	mux.Handle("GET /metrics", metrics.Handler())
	mux.HandleFunc("GET /openapi.yaml", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/yaml")
		w.Write(api.OpenAPI)
	})
	return platform.HTTP(mux, metrics), nil
}

func Run(ctx context.Context) error {
	container := dig.New()
	if err := container.Provide(func() (http.Handler, error) {
		return New(platform.Env("ORDERS_URL", "http://localhost:8091"), platform.Env("PAYMENTS_URL", "http://localhost:8092"))
	}); err != nil {
		return err
	}
	var serveErr error
	err := container.Invoke(func(handler http.Handler) {
		serveErr = platform.Serve(ctx, platform.Env("HTTP_ADDR", ":8090"), handler)
	})
	if err != nil {
		return err
	}
	return serveErr
}
