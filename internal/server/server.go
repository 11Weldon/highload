// Package server implements the HTTP layer and the ingest pipeline:
//
//	POST /ingest -> channel -> analytics worker -> cache writer (goroutines)
//	GET  /analyze  -> cached analytics snapshot (Redis, memory fallback)
//	GET  /metrics  -> Prometheus exposition
//	GET  /healthz  -> liveness/readiness
package server

import (
	"context"
	"encoding/json"
	"log"
	"net/http"
	"strconv"
	"sync/atomic"
	"time"

	"simple-service/internal/analytics"
	"simple-service/internal/cache"
	"simple-service/internal/metrics"
)

// Server holds shared state for handlers and the pipeline goroutines.
type Server struct {
	events    chan analytics.MetricEvent
	engine    *analytics.Engine
	store     *cache.Store
	anomalies atomic.Int64 // total anomalies this process
	ingested  atomic.Int64
	started   time.Time
	pipeline  []string
}

// New builds the server and launches the background pipeline.
func New(engine *analytics.Engine, store *cache.Store, buffer int) *Server {
	s := &Server{
		events:   make(chan analytics.MetricEvent, buffer),
		engine:   engine,
		store:    store,
		started:  time.Now(),
		pipeline: []string{"ingest", "analytics-worker", "cache-writer"},
	}
	go s.analyticsWorker()
	go s.anomalyRateLoop()
	return s
}

// analyticsWorker is the single consumer of the events channel: it keeps
// events in ingestion order (required for a correct sliding window) and
// fans results out to the cache writer.
func (s *Server) analyticsWorker() {
	ctx := context.Background()
	for ev := range s.events {
		metrics.PipelineBacklog.Set(float64(len(s.events)))
		res := s.engine.Process(ev)

		s.ingested.Add(1)
		metrics.IngestTotal.Inc()
		metrics.RollingAvgCPU.Set(res.RollingAvgCPU)
		metrics.RollingAvgRPS.Set(res.RollingAvgRPS)
		metrics.ForecastRPS.Set(res.ForecastRPS)

		if len(res.Anomalies) > 0 {
			s.anomalies.Add(int64(len(res.Anomalies)))
			metrics.AnomaliesTotal.Add(float64(len(res.Anomalies)))
			for _, a := range res.Anomalies {
				s.store.AppendAnomaly(ctx, map[string]any{
					"field":     a.Field,
					"z_score":   a.ZScore,
					"value_cpu": a.Event.CPU,
					"value_rps": a.Event.RPS,
					"ts":        a.Event.Timestamp.Format(time.RFC3339),
				})
			}
			log.Printf("anomaly: field=%s z=%.2f cpu=%.1f rps=%.1f",
				res.Anomalies[0].Field, res.Anomalies[0].ZScore, ev.CPU, ev.RPS)
		}

		s.store.SaveLatest(ctx, cache.Latest{
			RollingAvgCPU: res.RollingAvgCPU,
			RollingAvgRPS: res.RollingAvgRPS,
			ForecastRPS:   res.ForecastRPS,
			WindowCount:   res.WindowStats.Count,
			AnomalyCount:  s.anomalies.Load(),
			UpdatedAt:     time.Now(),
		})
	}
}

// anomalyRateLoop recomputes anomalies-per-minute every 5s (rolling 60s).
// Uses the process-lifetime counter delta over the last minute.
func (s *Server) anomalyRateLoop() {
	var minuteAgo int64
	t := time.NewTicker(5 * time.Second)
	defer t.Stop()
	for range t.C {
		cur := s.anomalies.Load()
		metrics.AnomalyRate.Set(float64(cur - minuteAgo))
		minuteAgo = cur
	}
}

// Handler builds the HTTP mux with instrumentation middleware.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /ingest", s.handleIngest)
	mux.HandleFunc("GET /ingest", s.handleIngest) // load-test convenience: ?cpu=&rps=
	mux.HandleFunc("GET /analyze", s.handleAnalyze)
	mux.HandleFunc("GET /healthz", s.handleHealth)
	mux.HandleFunc("GET /readyz", s.handleReady)
	return s.instrument(mux)
}

// instrument wraps the mux with request counter + latency histogram.
func (s *Server) instrument(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		rec := &statusRecorder{ResponseWriter: w, code: http.StatusOK}
		next.ServeHTTP(rec, r)
		metrics.RequestsTotal.WithLabelValues(r.URL.Path, strconv.Itoa(rec.code), r.Method).Inc()
		metrics.RequestDuration.WithLabelValues(r.URL.Path).Observe(time.Since(start).Seconds())
	})
}

type statusRecorder struct {
	http.ResponseWriter
	code int
}

func (r *statusRecorder) WriteHeader(code int) {
	r.code = code
	r.ResponseWriter.WriteHeader(code)
}

// handleIngest accepts a telemetry event: {"timestamp":..., "cpu":..., "rps":...}
func (s *Server) handleIngest(w http.ResponseWriter, r *http.Request) {
	var ev analytics.MetricEvent
	if r.Method == http.MethodPost {
		dec := json.NewDecoder(r.Body)
		dec.DisallowUnknownFields()
		if err := dec.Decode(&ev); err != nil {
			metrics.IngestErrors.Inc()
			httpError(w, http.StatusBadRequest, "invalid JSON: "+err.Error())
			return
		}
	} else {
		// GET variant lets plain load tools (ab) drive the pipeline too:
		// /ingest?cpu=42.5&rps=1000
		q := r.URL.Query()
		ev.CPU, _ = strconv.ParseFloat(q.Get("cpu"), 64)
		ev.RPS, _ = strconv.ParseFloat(q.Get("rps"), 64)
	}
	if ev.Timestamp.IsZero() {
		ev.Timestamp = time.Now()
	}
	if ev.CPU < 0 || ev.CPU > 100 {
		metrics.IngestErrors.Inc()
		httpError(w, http.StatusBadRequest, "cpu must be in [0,100]")
		return
	}

	select {
	case s.events <- ev:
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusAccepted)
		json.NewEncoder(w).Encode(map[string]string{"status": "accepted"})
	default:
		// Backpressure: buffer full — shed load instead of queueing unbounded.
		metrics.IngestErrors.Inc()
		httpError(w, http.StatusServiceUnavailable, "ingest buffer full")
	}
}

// handleAnalyze returns the latest analytics snapshot.
func (s *Server) handleAnalyze(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
	defer cancel()

	lat, ok := s.store.GetLatest(ctx)
	if !ok {
		metrics.CacheOps.WithLabelValues("miss").Inc()
		httpError(w, http.StatusNotFound, "no analytics yet: POST some events to /ingest first")
		return
	}
	switch s.store.RecentAnomaliesSource(ctx) {
	case "redis":
		metrics.CacheOps.WithLabelValues("hit_redis").Inc()
	case "memory":
		metrics.CacheOps.WithLabelValues("hit_mem").Inc()
	}

	resp := map[string]any{
		"rolling_avg_cpu": lat.RollingAvgCPU,
		"rolling_avg_rps": lat.RollingAvgRPS,
		"forecast_rps":    lat.ForecastRPS,
		"window":          lat.WindowCount,
		"anomalies_total": lat.AnomalyCount,
		"uptime":          time.Since(s.started).Round(time.Second).String(),
		"pipeline":        s.pipeline,
		"recent_anomalies": s.store.RecentAnomalies(ctx, 10),
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(resp)
}

func (s *Server) handleHealth(w http.ResponseWriter, _ *http.Request) {
	w.WriteHeader(http.StatusOK)
	w.Write([]byte("ok"))
}

func (s *Server) handleReady(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), time.Second)
	defer cancel()
	// Ready when the pipeline drains fast; Redis outage degrades, not kills.
	if len(s.events) > cap(s.events)*9/10 {
		httpError(w, http.StatusServiceUnavailable, "ingest backlog too high")
		return
	}
	_ = s.store.Ping(ctx)
	w.WriteHeader(http.StatusOK)
	w.Write([]byte("ready"))
}

func httpError(w http.ResponseWriter, code int, msg string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(map[string]string{"error": msg})
}
