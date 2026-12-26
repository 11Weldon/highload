// Package metrics defines the Prometheus collectors exported by the service.
package metrics

import (
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promauto"
)

var (
	// RequestsTotal counts HTTP requests per endpoint and status code.
	RequestsTotal = promauto.NewCounterVec(
		prometheus.CounterOpts{
			Name: "service_requests_total",
			Help: "Total HTTP requests processed, by endpoint and code.",
		},
		[]string{"endpoint", "code", "method"},
	)

	// RequestDuration tracks latency distributions per endpoint.
	RequestDuration = promauto.NewHistogramVec(
		prometheus.HistogramOpts{
			Name:    "service_request_duration_seconds",
			Help:    "HTTP request latency in seconds.",
			Buckets: []float64{.001, .0025, .005, .01, .025, .05, .1, .25, .5, 1},
		},
		[]string{"endpoint"},
	)

	// IngestTotal counts ingested telemetry events.
	IngestTotal = promauto.NewCounter(
		prometheus.CounterOpts{
			Name: "service_ingest_total",
			Help: "Total telemetry events accepted by the ingest pipeline.",
		},
	)

	// IngestErrors counts rejected events (bad JSON, channel overflow).
	IngestErrors = promauto.NewCounter(
		prometheus.CounterOpts{
			Name: "service_ingest_errors_total",
			Help: "Total rejected telemetry events.",
		},
	)

	// AnomaliesTotal counts detected anomalies (spec: alert when >5/min).
	AnomaliesTotal = promauto.NewCounter(
		prometheus.CounterOpts{
			Name: "service_anomalies_total",
			Help: "Total anomalies detected by the z-score detector.",
		},
	)

	// AnomalyRate is anomalies detected in the current minute.
	AnomalyRate = promauto.NewGauge(
		prometheus.GaugeOpts{
			Name: "service_anomaly_rate_per_min",
			Help: "Anomalies detected in the rolling last minute.",
		},
	)

	// RollingAvgCPU / RollingAvgRPS / ForecastRPS expose the smoothed signal.
	RollingAvgCPU = promauto.NewGauge(
		prometheus.GaugeOpts{
			Name: "service_rolling_avg_cpu",
			Help: "Rolling average CPU over the analytics window.",
		},
	)
	RollingAvgRPS = promauto.NewGauge(
		prometheus.GaugeOpts{
			Name: "service_rolling_avg_rps",
			Help: "Rolling average RPS over the analytics window.",
		},
	)
	ForecastRPS = promauto.NewGauge(
		prometheus.GaugeOpts{
			Name: "service_forecast_rps",
			Help: "Next-value forecast: rolling mean of the window.",
		},
	)

	// CacheOps counts Redis reads for the /analyze path.
	CacheOps = promauto.NewCounterVec(
		prometheus.CounterOpts{
			Name: "service_cache_ops_total",
			Help: "Cache operations, by kind (hit_redis, hit_mem, miss).",
		},
		[]string{"kind"},
	)

	// PipelineBacklog shows how many events wait in the channel.
	PipelineBacklog = promauto.NewGauge(
		prometheus.GaugeOpts{
			Name: "service_pipeline_backlog",
			Help: "Events waiting in the ingest channel.",
		},
	)
)
