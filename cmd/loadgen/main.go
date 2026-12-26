// loadgen: fixed-rate load generator for load testing the service.
// Sends POST /ingest with realistic telemetry (cpu follows a random walk,
// occasional spikes to trigger the anomaly detector) at a target RPS.
//
// Architecture: a dedicated producer goroutine owns the ticker (never
// blocked by workers), a pool of workers performs the HTTP calls, and a
// collector aggregates results. Errors are classified for diagnostics.
//
// Usage:
//
//	go run ./cmd/loadgen -url http://localhost:8080 -rate 1000 -duration 5m
package main

import (
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"math"
	"math/rand"
	"net"
	"net/http"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

type result struct {
	err  error
	code int
	d    time.Duration
}

func main() {
	url := flag.String("url", "http://localhost:8080", "target base URL")
	rate := flag.Int("rate", 1000, "target requests per second")
	duration := flag.Duration("duration", 5*time.Minute, "test duration")
	spikeEvery := flag.Duration("spike-every", 20*time.Second, "inject a CPU spike every N (0 = never)")
	conns := flag.Int("conns", 64, "worker pool size / max connections")
	flag.Parse()

	client := &http.Client{
		Transport: &http.Transport{
			MaxIdleConns:        *conns,
			MaxIdleConnsPerHost: *conns,
			DialContext:         (&net.Dialer{Timeout: 2 * time.Second}).DialContext,
		},
		Timeout: 5 * time.Second,
	}

	var sent, dropped atomic.Int64
	var ok, failed atomic.Int64
	var firstErr atomic.Value
	errClasses := make(map[string]*int64)
	classify := func(e error) string {
		s := e.Error()
		switch {
		case strings.Contains(s, "connection refused"):
			return "refused"
		case strings.Contains(s, "connection reset"):
			return "reset"
		case strings.Contains(s, "EOF"):
			return "eof"
		case strings.Contains(s, "timeout") || strings.Contains(s, "deadline"):
			return "timeout"
		default:
			return "other"
		}
	}

	jobs := make(chan struct{})
	results := make(chan result, 8192)

	// Shared telemetry level: a slow random walk ([-8, 8]) plus rare spikes.
	// Written only by the producer, read by workers — close enough to atomic.
	walk := int64(0) // scaled by 100 to stay integral
	spike := int64(0)

	var workers sync.WaitGroup

	// Workers.
	for i := 0; i < *conns; i++ {
		workers.Add(1)
		go func() {
			defer workers.Done()
			for range jobs {
				level := float64(atomic.LoadInt64(&walk))/100 + float64(atomic.LoadInt64(&spike))*30
				cpu := 40 + rand.NormFloat64()*5 + level
				if cpu < 1 {
					cpu = 1
				}
				if cpu > 99 {
					cpu = 99
				}
				body, _ := json.Marshal(map[string]any{
					"timestamp": time.Now().UTC().Format(time.RFC3339Nano),
					"cpu":       math.Round(cpu*10) / 10,
					"rps":       *rate,
				})
				start := time.Now()
				resp, err := client.Post(*url+"/ingest", "application/json", bytes.NewReader(body))
				r := result{err: err, d: time.Since(start)}
				if resp != nil {
					r.code = resp.StatusCode
					// Drain the body so the Transport can reuse the
					// keep-alive connection (otherwise: ephemeral port
					// exhaustion — "cannot assign requested address").
					io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<20))
					resp.Body.Close()
				}
				results <- r
			}
		}()
	}

	// Producer: owns the ticker, never blocks on workers. Batches of
	// burst events every tickBatch interval: a 20ms ticker is immune to
	// runtime-timer starvation under load, unlike a 1ms one.
	const tickBatch = 20 * time.Millisecond
	burst := int(math.Ceil(float64(*rate) * tickBatch.Seconds()))
	if burst < 1 {
		burst = 1
	}
	stop := make(chan struct{})
	go func() {
		defer close(jobs)
		tick := time.NewTicker(tickBatch)
		defer tick.Stop()
		seq := int64(0)
		for {
			select {
			case <-stop:
				return
			case <-tick.C:
				seq++
				// advance the random walk, clamped to [-8, +8]
				w := atomic.LoadInt64(&walk) + int64(rand.NormFloat64()*30*float64(burst)/10)
				if w > 800 {
					w = 800
				}
				if w < -800 {
					w = -800
				}
				atomic.StoreInt64(&walk, w)
				atomic.StoreInt64(&spike, 0)
				if *spikeEvery > 0 && int64(tickBatch)*seq%int64(*spikeEvery) < int64(tickBatch) {
					atomic.StoreInt64(&spike, 1) // one event of this batch carries a spike
				}
				for i := 0; i < burst; i++ {
					sent.Add(1)
					select {
					case jobs <- struct{}{}:
					default:
						dropped.Add(1) // worker pool saturated — report honestly
					}
				}
			}
		}
	}()

	// Collector.
	lat := make([]time.Duration, 0, 1<<21)
	collected := make(chan struct{})
	go func() {
		defer close(collected)
		for r := range results {
			lat = append(lat, r.d)
			if r.err != nil {
				failed.Add(1)
				if firstErr.Load() == nil {
					firstErr.Store(r.err.Error())
				}
				c := classify(r.err)
				if errClasses[c] == nil {
					errClasses[c] = new(int64)
				}
				atomic.AddInt64(errClasses[c], 1)
				continue
			}
			if r.code == http.StatusAccepted {
				ok.Add(1)
			} else {
				failed.Add(1)
				c := fmt.Sprintf("http_%d", r.code)
				if errClasses[c] == nil {
					errClasses[c] = new(int64)
				}
				atomic.AddInt64(errClasses[c], 1)
			}
		}
	}()

	start := time.Now()
	fmt.Printf("loadgen: target %d RPS for %s against %s (workers=%d)\n", *rate, *duration, *url, *conns)
	time.Sleep(*duration)
	close(stop) // producer stops issuing and closes jobs
	workers.Wait() // workers drain, send final results, exit
	close(results)
	<-collected

	total := time.Since(start)
	sort.Slice(lat, func(i, j int) bool { return lat[i] < lat[j] })
	pct := func(p float64) time.Duration {
		if len(lat) == 0 {
			return 0
		}
		return lat[int(float64(len(lat)-1)*p)]
	}
	fmt.Printf(`
============ loadgen summary =============
target RPS    : %d
duration      : %s
sent          : %d (dropped by saturated pool: %d)
2xx           : %d
failed        : %d
achieved RPS  : %.0f
latency min   : %s
latency p50   : %s
latency p95   : %s
latency p99   : %s
latency max   : %s
errors        : %s
first error   : %s
==========================================
`,
		*rate, total.Round(time.Millisecond), sent.Load(), dropped.Load(),
		ok.Load(), failed.Load(),
		float64(ok.Load())/total.Seconds(),
		pct(0), pct(0.50), pct(0.95), pct(0.99), pct(1), errDesc(errClasses), firstErrString(firstErr))
}

func firstErrString(v atomic.Value) string {
	if s, ok := v.Load().(string); ok {
		return s
	}
	return "none"
}

func errDesc(m map[string]*int64) string {
	if len(m) == 0 {
		return "none"
	}
	var parts []string
	for k, v := range m {
		parts = append(parts, fmt.Sprintf("%s=%d", k, *v))
	}
	sort.Strings(parts)
	return strings.Join(parts, " ")
}
