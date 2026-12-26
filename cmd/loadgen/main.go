// loadgen: fixed-rate load generator for load testing the service.
// Sends POST /ingest with realistic telemetry (cpu follows a random walk,
// occasional spikes to trigger the anomaly detector) at a target RPS.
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
	"math"
	"math/rand"
	"net/http"
	"runtime"
	"sort"
	"sync"
	"sync/atomic"
	"time"
)

func main() {
	url := flag.String("url", "http://localhost:8080", "target base URL")
	rate := flag.Int("rate", 1000, "target requests per second")
	duration := flag.Duration("duration", 5*time.Minute, "test duration")
	spikeEvery := flag.Duration("spike-every", 20*time.Second, "inject a CPU spike every N (0 = never)")
	conns := flag.Int("conns", 200, "max parallel connections")
	flag.Parse()

	client := &http.Client{
		Transport: &http.Transport{MaxIdleConns: *conns, MaxIdleConnsPerHost: *conns},
		Timeout:   5 * time.Second,
	}

	var sent, ok, failed atomic.Int64
	latMu := sync.Mutex{}
	lat := make([]time.Duration, 0, 1<<20)

	// Random-walk CPU level so the z-score detector sees realistic variance.
	// Declared before the workers: they capture it by closure.
	walkState := 0.0
	walk := func() float64 {
		walkState = math.Max(-8, math.Min(8, walkState+rand.NormFloat64()*0.3))
		return walkState
	}

	var wg sync.WaitGroup
	jobs := make(chan struct{}, *conns*4)
	for i := 0; i < *conns; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range jobs {
				cpu := 40 + rand.NormFloat64()*5 + walk()
				body, _ := json.Marshal(map[string]any{
					"timestamp": time.Now().UTC().Format(time.RFC3339Nano),
					"cpu":       math.Round(math.Min(math.Max(cpu, 1), 99)*10) / 10,
					"rps":       *rate,
				})
				start := time.Now()
				resp, err := client.Post(*url+"/ingest", "application/json", bytes.NewReader(body))
				el := time.Since(start)
				latMu.Lock()
				lat = append(lat, el)
				latMu.Unlock()
				if err != nil {
					failed.Add(1)
					continue
				}
				resp.Body.Close()
				if resp.StatusCode == http.StatusAccepted {
					ok.Add(1)
				} else {
					failed.Add(1)
				}
			}
		}()
	}

	stop := time.After(*duration)
	tick := time.NewTicker(time.Second / time.Duration(*rate))
	defer tick.Stop()

	start := time.Now()
	fmt.Printf("loadgen: target %d RPS for %s against %s\n", *rate, *duration, *url)
	seq := 0
loop:
	for {
		select {
		case <-stop:
			break loop
		case <-tick.C:
			seq++
			if *spikeEvery > 0 && seq%int(*spikeEvery/(time.Second/time.Duration(*rate))) == 0 {
				walkState = 30 // spike: pushes cpu far outside 2σ -> anomaly
			}
			sent.Add(1)
			jobs <- struct{}{}
		}
	}
	close(jobs)
	wg.Wait()

	total := time.Since(start)
	sort.Slice(lat, func(i, j int) bool { return lat[i] < lat[j] })
	pct := func(p float64) time.Duration {
		if len(lat) == 0 {
			return 0
		}
		return lat[int(float64(len(lat)-1)*p)]
	}
	fmt.Printf(`
============ loadgen summary ============
target RPS    : %d
duration      : %s
sent          : %d
2xx           : %d
failed        : %d
achieved RPS  : %.0f
latency min   : %s
latency p50   : %s
latency p95   : %s
latency p99   : %s
latency max   : %s
goroutines    : %d
=========================================
`,
		*rate, total.Round(time.Millisecond), sent.Load(), ok.Load(), failed.Load(),
		float64(sent.Load())/total.Seconds(),
		pct(0), pct(0.50), pct(0.95), pct(0.99), pct(1), runtime.NumGoroutine())
}
