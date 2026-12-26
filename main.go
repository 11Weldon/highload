// simple-service: high-load telemetry service with statistical analytics.
//
// Endpoints:
//   POST/GET /ingest   — accept a metric event {timestamp, cpu, rps}
//   GET      /analyze  — rolling average, forecast, z-score anomalies
//   GET      /metrics  — Prometheus exposition
//   GET      /healthz  — liveness
//   GET      /readyz   — readiness
//
// pprof is served on the secondary port (PROF_PORT, default :6060).
package main

import (
	"context"
	"log"
	"net/http"
	_ "net/http/pprof" // registers /debug/pprof on DefaultServeMux
	"os"
	"os/signal"
	"strconv"
	"syscall"
	"time"

	"github.com/prometheus/client_golang/prometheus/promhttp"

	"simple-service/internal/analytics"
	"simple-service/internal/cache"
	"simple-service/internal/server"
)

func envStr(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

func envInt(key string, def int) int {
	if v := os.Getenv(key); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			return n
		}
	}
	return def
}

func envFloat(key string, def float64) float64 {
	if v := os.Getenv(key); v != "" {
		if f, err := strconv.ParseFloat(v, 64); err == nil {
			return f
		}
	}
	return def
}

func main() {
	port := envStr("PORT", "8080")
	profPort := envStr("PROF_PORT", ":6060")
	redisAddr := envStr("REDIS_ADDR", "localhost:6379")
	window := envInt("ANALYTICS_WINDOW", analytics.WindowSize)
	zThresh := envFloat("ANALYTICS_Z_THRESHOLD", analytics.DefaultZThreshold)
	buffer := envInt("INGEST_BUFFER", 10000)

	log.Printf("starting simple-service: port=%s redis=%s window=%d z=%.1f buffer=%d",
		port, redisAddr, window, zThresh, buffer)

	engine := analytics.NewEngine(window, zThresh)
	store := cache.New(redisAddr)
	srv := server.New(engine, store, buffer)

	// pprof on a secondary mux (DefaultServeMux via the blank import).
	go func() {
		log.Printf("pprof on %s/debug/pprof/", profPort)
		if err := http.ListenAndServe(profPort, http.DefaultServeMux); err != nil {
			log.Printf("pprof server stopped: %v", err)
		}
	}()

	mux := http.NewServeMux()
	mux.Handle("/metrics", promhttp.Handler())
	mux.Handle("/", srv.Handler())

	httpSrv := &http.Server{
		Addr:              ":" + port,
		Handler:           mux,
		ReadHeaderTimeout: 5 * time.Second,
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	go func() {
		log.Printf("HTTP listening on :%s", port)
		if err := httpSrv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			log.Fatalf("listen: %v", err)
		}
	}()

	<-ctx.Done()
	log.Println("shutting down...")
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	httpSrv.Shutdown(shutdownCtx)
	log.Printf("done: ingested events processed cleanly")
}
