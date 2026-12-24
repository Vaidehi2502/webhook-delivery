// Package metrics exposes Prometheus metrics for the service: delivery attempt
// counters, a delivery-latency histogram, and queue-depth / dead-letter gauges
// sampled from Postgres at scrape time.
package metrics

import (
	"context"
	"log/slog"
	"net/http"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/collectors"
	"github.com/prometheus/client_golang/prometheus/promhttp"
)

// QueueCounter reports the number of deliveries in each status. The queue
// collector calls it once per scrape.
type QueueCounter interface {
	CountDeliveriesByStatus(ctx context.Context) (map[string]int64, error)
}

// Metrics owns a private registry and the service's metrics. The delivery
// counters and histogram are populated by the worker; the queue gauges are
// sampled from the database on every scrape, so they work in any process.
type Metrics struct {
	reg      *prometheus.Registry
	attempts *prometheus.CounterVec
	latency  prometheus.Histogram
}

// New builds and registers the metrics. qc supplies queue depth; log records a
// scrape-time query failure without failing the scrape.
func New(qc QueueCounter, log *slog.Logger) *Metrics {
	m := &Metrics{
		reg: prometheus.NewRegistry(),
		attempts: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "wds_delivery_attempts_total",
			Help: "Total delivery attempts by terminal/retry outcome.",
		}, []string{"outcome"}),
		latency: prometheus.NewHistogram(prometheus.HistogramOpts{
			Name:    "wds_delivery_duration_seconds",
			Help:    "Duration of a single delivery HTTP attempt.",
			Buckets: prometheus.DefBuckets,
		}),
	}
	m.reg.MustRegister(
		m.attempts,
		m.latency,
		&queueCollector{qc: qc, log: log},
		collectors.NewGoCollector(),
		collectors.NewProcessCollector(collectors.ProcessCollectorOpts{}),
	)
	// Initialise known outcome series to zero so they appear before the first
	// delivery.
	for _, o := range []string{"succeeded", "retry", "dead"} {
		m.attempts.WithLabelValues(o)
	}
	return m
}

// RecordAttempt implements delivery.Recorder.
func (m *Metrics) RecordAttempt(outcome string, latency time.Duration) {
	m.attempts.WithLabelValues(outcome).Inc()
	m.latency.Observe(latency.Seconds())
}

// Handler serves the metrics in the Prometheus text exposition format.
func (m *Metrics) Handler() http.Handler {
	return promhttp.HandlerFor(m.reg, promhttp.HandlerOpts{})
}

// queueCollector samples delivery counts per status at scrape time.
type queueCollector struct {
	qc  QueueCounter
	log *slog.Logger
}

var queueDesc = prometheus.NewDesc(
	"wds_deliveries",
	"Number of deliveries by status (pending is queue depth, dead is the DLQ size).",
	[]string{"status"}, nil,
)

func (c *queueCollector) Describe(ch chan<- *prometheus.Desc) { ch <- queueDesc }

func (c *queueCollector) Collect(ch chan<- prometheus.Metric) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	counts, err := c.qc.CountDeliveriesByStatus(ctx)
	if err != nil {
		if c.log != nil {
			c.log.Error("metrics: count deliveries failed", "error", err)
		}
		return
	}
	for _, status := range []string{"pending", "in_flight", "succeeded", "dead"} {
		ch <- prometheus.MustNewConstMetric(queueDesc, prometheus.GaugeValue, float64(counts[status]), status)
	}
}
