package platform

import (
	"context"
	"net/http"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promhttp"
)

type Metrics struct {
	registry *prometheus.Registry
	requests *prometheus.CounterVec
	duration *prometheus.HistogramVec
}

func NewMetrics(pool *pgxpool.Pool, payments bool) *Metrics {
	registry := prometheus.NewRegistry()
	metrics := &Metrics{registry: registry, requests: prometheus.NewCounterVec(prometheus.CounterOpts{Name: "market_http_requests_total", Help: "HTTP requests by route and status."}, []string{"method", "route", "status"}), duration: prometheus.NewHistogramVec(prometheus.HistogramOpts{Name: "market_http_duration_seconds", Help: "HTTP request duration.", Buckets: prometheus.DefBuckets}, []string{"method", "route"})}
	registry.MustRegister(metrics.requests, metrics.duration, prometheus.NewGoCollector(), prometheus.NewProcessCollector(prometheus.ProcessCollectorOpts{}))
	if pool != nil {
		registry.MustRegister(&databaseMetrics{pool: pool, payments: payments,
			outbox:   prometheus.NewDesc("market_outbox_pending", "Unpublished messages.", nil, nil),
			age:      prometheus.NewDesc("market_outbox_oldest_seconds", "Age of oldest unpublished message.", nil, nil),
			inbox:    prometheus.NewDesc("market_inbox_pending", "Messages awaiting business processing.", nil, nil),
			rejected: prometheus.NewDesc("market_inbox_rejected", "Rejected business messages.", nil, nil),
			up:       prometheus.NewDesc("market_database_up", "Whether metric queries succeeded.", nil, nil),
			results:  prometheus.NewDesc("market_payments", "Persisted payment results.", []string{"result"}, nil),
		})
	}
	return metrics
}
func (metrics *Metrics) Observe(method, route string, status int, duration time.Duration) {
	metrics.requests.WithLabelValues(method, route, strconv.Itoa(status)).Inc()
	metrics.duration.WithLabelValues(method, route).Observe(duration.Seconds())
}
func (metrics *Metrics) Handler() http.Handler {
	return promhttp.HandlerFor(metrics.registry, promhttp.HandlerOpts{})
}

type databaseMetrics struct {
	pool                                      *pgxpool.Pool
	payments                                  bool
	outbox, age, inbox, rejected, up, results *prometheus.Desc
}

func (metrics *databaseMetrics) Describe(ch chan<- *prometheus.Desc) {
	for _, desc := range []*prometheus.Desc{metrics.outbox, metrics.age, metrics.inbox, metrics.rejected, metrics.up, metrics.results} {
		ch <- desc
	}
}
func (metrics *databaseMetrics) Collect(ch chan<- prometheus.Metric) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	var outbox, inbox, rejected float64
	var age float64
	err := metrics.pool.QueryRow(ctx, `SELECT
	 (SELECT count(*) FROM outbox WHERE published_at IS NULL),
	 (SELECT COALESCE(EXTRACT(EPOCH FROM now()-min(created_at)),0) FROM outbox WHERE published_at IS NULL),
	 (SELECT count(*) FROM inbox WHERE processed_at IS NULL AND rejected_at IS NULL),
	 (SELECT count(*) FROM inbox WHERE rejected_at IS NOT NULL)`).Scan(&outbox, &age, &inbox, &rejected)
	if err != nil {
		ch <- prometheus.MustNewConstMetric(metrics.up, prometheus.GaugeValue, 0)
		return
	}
	ch <- prometheus.MustNewConstMetric(metrics.up, prometheus.GaugeValue, 1)
	for _, entry := range []struct {
		desc  *prometheus.Desc
		value float64
	}{{metrics.outbox, outbox}, {metrics.age, age}, {metrics.inbox, inbox}, {metrics.rejected, rejected}} {
		ch <- prometheus.MustNewConstMetric(entry.desc, prometheus.GaugeValue, entry.value)
	}
	if !metrics.payments {
		return
	}
	for _, result := range []string{"succeeded", "failed"} {
		var count float64
		if err := metrics.pool.QueryRow(ctx, "SELECT count(*) FROM payments WHERE result=$1", result).Scan(&count); err != nil {
			return
		}
		ch <- prometheus.MustNewConstMetric(metrics.results, prometheus.GaugeValue, count, result)
	}
}
