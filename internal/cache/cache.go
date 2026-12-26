// Package cache stores the latest analytics snapshot and recent anomalies
// in Redis, with an in-memory fallback so the service keeps working when
// Redis is unavailable (resilience requirement for the load test).
package cache

import (
	"context"
	"encoding/json"
	"log"
	"sync"
	"time"

	"github.com/redis/go-redis/v9"
)

const (
	keyLatest    = "highload:analytics:latest"
	keyAnomalies = "highload:analytics:anomalies"
	anomalyCap   = 100
	defaultTTL   = 30 * time.Second
)

// Latest is the cached analytics snapshot served by GET /analyze.
type Latest struct {
	RollingAvgCPU float64   `json:"rolling_avg_cpu"`
	RollingAvgRPS float64   `json:"rolling_avg_rps"`
	ForecastRPS   float64   `json:"forecast_rps"`
	WindowCount   int       `json:"window_count"`
	AnomalyCount  int64     `json:"anomaly_count"`
	UpdatedAt     time.Time `json:"updated_at"`
}

// Store is a Redis-backed store with in-memory shadow state.
type Store struct {
	rdb    *redis.Client
	ttl    time.Duration
	mu     sync.RWMutex
	memLat Latest
	memAno []map[string]any
}

// New connects to Redis at addr. If the ping fails the store still works,
// memory-only, and retries lazily on each write.
func New(addr string) *Store {
	s := &Store{ttl: defaultTTL}
	if addr != "" {
		s.rdb = redis.NewClient(&redis.Options{Addr: addr, DialTimeout: 2 * time.Second})
	}
	return s
}

// SaveLatest publishes the snapshot to Redis and to the in-memory shadow.
func (s *Store) SaveLatest(ctx context.Context, l Latest) {
	s.mu.Lock()
	s.memLat = l
	s.mu.Unlock()
	if s.rdb == nil {
		return
	}
	b, err := json.Marshal(l)
	if err != nil {
		return
	}
	if err := s.rdb.Set(ctx, keyLatest, b, s.ttl).Err(); err != nil {
		log.Printf("cache: redis SET latest failed: %v", err)
	}
}

// GetLatest returns the snapshot from Redis, falling back to memory.
func (s *Store) GetLatest(ctx context.Context) (Latest, bool) {
	if s.rdb != nil {
		b, err := s.rdb.Get(ctx, keyLatest).Bytes()
		if err == nil {
			var l Latest
			if json.Unmarshal(b, &l) == nil {
				return l, true
			}
		}
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.memLat, !s.memLat.UpdatedAt.IsZero()
}

// AppendAnomaly pushes an anomaly record to a capped Redis list (and memory).
func (s *Store) AppendAnomaly(ctx context.Context, a map[string]any) {
	s.mu.Lock()
	s.memAno = append(s.memAno, a)
	if len(s.memAno) > anomalyCap {
		s.memAno = s.memAno[len(s.memAno)-anomalyCap:]
	}
	s.mu.Unlock()
	if s.rdb == nil {
		return
	}
	b, err := json.Marshal(a)
	if err != nil {
		return
	}
	pipe := s.rdb.Pipeline()
	pipe.LPush(ctx, keyAnomalies, b)
	pipe.LTrim(ctx, keyAnomalies, 0, anomalyCap-1)
	if _, err := pipe.Exec(ctx); err != nil {
		log.Printf("cache: redis anomaly append failed: %v", err)
	}
}

// RecentAnomalies returns up to n latest anomaly records (newest first).
func (s *Store) RecentAnomalies(ctx context.Context, n int) []map[string]any {
	if s.rdb != nil {
		vals, err := s.rdb.LRange(ctx, keyAnomalies, 0, int64(n-1)).Result()
		if err == nil {
			out := make([]map[string]any, 0, len(vals))
			for _, v := range vals {
				var m map[string]any
				if json.Unmarshal([]byte(v), &m) == nil {
					out = append(out, m)
				}
			}
			return out
		}
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]map[string]any, len(s.memAno))
	copy(out, s.memAno)
	if len(out) > n {
		out = out[:n]
	}
	return out
}

// Ping reports Redis health for the readiness probe.
func (s *Store) Ping(ctx context.Context) bool {
	if s.rdb == nil {
		return false
	}
	return s.rdb.Ping(ctx).Err() == nil
}

// RecentAnomaliesSource reports which backing store serves reads:
// "redis" when connected, "memory" otherwise.
func (s *Store) RecentAnomaliesSource(ctx context.Context) string {
	if s.Ping(ctx) {
		return "redis"
	}
	return "memory"
}
