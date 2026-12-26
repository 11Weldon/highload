// Package analytics implements the statistical core of the service:
// a rolling-average smoother (forecast) and a z-score anomaly detector.
// Everything is pure Go — no external ML dependencies.
package analytics

import (
	"math"
	"sync"
	"time"
)

// WindowSize is the number of events kept in the sliding window (spec: 50).
const WindowSize = 50

// DefaultZThreshold is the z-score threshold above which an event is
// considered anomalous (spec: threshold > 2σ).
const DefaultZThreshold = 2.0

// MetricEvent is a single telemetry sample ingested by the service.
type MetricEvent struct {
	Timestamp time.Time `json:"timestamp"`
	CPU       float64   `json:"cpu"` // CPU utilisation, percent 0..100
	RPS       float64   `json:"rps"` // observed requests per second
}

// Anomaly describes a detected outlier.
type Anomaly struct {
	Field   string      `json:"field"` // "cpu" or "rps"
	Event   MetricEvent `json:"event"`
	ZScore  float64     `json:"z_score"`
	Detected time.Time  `json:"detected"`
}

// Stats is a statistical summary of the current window.
type Stats struct {
	Count   int     `json:"count"`
	MeanCPU float64 `json:"mean_cpu"`
	MeanRPS float64 `json:"mean_rps"`
	StdCPU  float64 `json:"std_cpu"`
	StdRPS  float64 `json:"std_rps"`
}

// Analysis is the result of processing one event through the engine.
type Analysis struct {
	Event         MetricEvent  `json:"event"`
	RollingAvgCPU float64      `json:"rolling_avg_cpu"`
	RollingAvgRPS float64      `json:"rolling_avg_rps"`
	ForecastRPS   float64      `json:"forecast_rps"` // next-value forecast = window mean
	ZScoreCPU     float64      `json:"zscore_cpu"`
	ZScoreRPS     float64      `json:"zscore_rps"`
	Anomalies     []Anomaly    `json:"anomalies,omitempty"`
	WindowStats   Stats        `json:"window_stats"`
}

// RollingWindow is a fixed-size circular buffer over MetricEvents.
// Push and Snapshot are safe for concurrent use.
type RollingWindow struct {
	mu   sync.Mutex
	buf  []MetricEvent
	head int // index of the oldest element
	size int
}

// NewRollingWindow creates a window of capacity n (n <= 0 -> WindowSize).
func NewRollingWindow(n int) *RollingWindow {
	if n <= 0 {
		n = WindowSize
	}
	return &RollingWindow{buf: make([]MetricEvent, n)}
}

// Push appends an event, evicting the oldest one when the window is full.
func (w *RollingWindow) Push(e MetricEvent) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.size < len(w.buf) {
		w.buf[(w.head+w.size)%len(w.buf)] = e
		w.size++
		return
	}
	w.buf[w.head] = e
	w.head = (w.head + 1) % len(w.buf)
}

// Snapshot returns a copy of the window contents in insertion order.
func (w *RollingWindow) Snapshot() []MetricEvent {
	w.mu.Lock()
	defer w.mu.Unlock()
	out := make([]MetricEvent, 0, w.size)
	for i := 0; i < w.size; i++ {
		out = append(out, w.buf[(w.head+i)%len(w.buf)])
	}
	return out
}

// Stats computes mean and population standard deviation over the window.
func (w *RollingWindow) Stats() Stats {
	events := w.Snapshot()
	s := Stats{Count: len(events)}
	if len(events) == 0 {
		return s
	}
	var sc, sr float64
	for _, e := range events {
		sc += e.CPU
		sr += e.RPS
	}
	s.MeanCPU = sc / float64(len(events))
	s.MeanRPS = sr / float64(len(events))
	for _, e := range events {
		s.StdCPU += (e.CPU - s.MeanCPU) * (e.CPU - s.MeanCPU)
		s.StdRPS += (e.RPS - s.MeanRPS) * (e.RPS - s.MeanRPS)
	}
	s.StdCPU = math.Sqrt(s.StdCPU / float64(len(events)))
	s.StdRPS = math.Sqrt(s.StdRPS / float64(len(events)))
	return s
}

// Detector flags events whose z-score against the reference window
// exceeds the configured threshold.
type Detector struct {
	z float64
}

// NewDetector returns a detector with the given z threshold (<=0 -> default).
func NewDetector(z float64) *Detector {
	if z <= 0 {
		z = DefaultZThreshold
	}
	return &Detector{z: z}
}

// ZThreshold exposes the configured threshold.
func (d *Detector) ZThreshold() float64 { return d.z }

// Detect compares the event against the reference window stats and returns
// every field (cpu, rps) whose z-score exceeds the threshold.
// Degenerate zero-variance windows produce no anomalies (z = 0).
func (d *Detector) Detect(e MetricEvent, ref Stats) []Anomaly {
	var out []Anomaly
	now := time.Now()
	if ref.Count > 0 {
		if ref.StdRPS > 1e-9 {
			z := (e.RPS - ref.MeanRPS) / ref.StdRPS
			if math.Abs(z) > d.z {
				out = append(out, Anomaly{Field: "rps", Event: e, ZScore: math.Round(z*1000) / 1000, Detected: now})
			}
		}
		if ref.StdCPU > 1e-9 {
			z := (e.CPU - ref.MeanCPU) / ref.StdCPU
			if math.Abs(z) > d.z {
				out = append(out, Anomaly{Field: "cpu", Event: e, ZScore: math.Round(z*1000) / 1000, Detected: now})
			}
		}
	}
	return out
}

// Engine wires a history window and a detector together. It is NOT
// concurrency-safe on its own: exactly one goroutine (the analytics
// worker in internal/server) drives it, in ingestion order.
type Engine struct {
	window   *RollingWindow // history of the previous N events
	detector *Detector
}

// NewEngine builds an engine with a window of n events and z threshold.
func NewEngine(n int, z float64) *Engine {
	return &Engine{window: NewRollingWindow(n), detector: NewDetector(z)}
}

// Process evaluates one incoming event against the current history,
// then folds the event into the history window. The forecast for the
// next value is the rolling mean of the (updated) window.
func (e *Engine) Process(ev MetricEvent) Analysis {
	ref := e.window.Stats() // stats BEFORE the event enters the window
	anoms := e.detector.Detect(ev, ref)

	e.window.Push(ev)
	after := e.window.Stats()

	if anoms == nil {
		anoms = []Anomaly{}
	}
	return Analysis{
		Event:         ev,
		RollingAvgCPU: round2(after.MeanCPU),
		RollingAvgRPS: round2(after.MeanRPS),
		ForecastRPS:   round2(after.MeanRPS),
		ZScoreCPU:     zScore(ev.CPU, ref.MeanCPU, ref.StdCPU),
		ZScoreRPS:     zScore(ev.RPS, ref.MeanRPS, ref.StdRPS),
		Anomalies:     anoms,
		WindowStats:   after,
	}
}

func zScore(x, mean, std float64) float64 {
	if std <= 1e-9 {
		return 0
	}
	return math.Round(((x-mean)/std)*1000) / 1000
}

func round2(v float64) float64 { return math.Round(v*100) / 100 }
