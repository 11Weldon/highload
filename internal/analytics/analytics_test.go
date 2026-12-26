package analytics

import (
	"math"
	"math/rand"
	"testing"
	"time"
)

// synthSeries generates a realistic synthetic CPU series: a slow sine drift
// plus gaussian noise, and injects `spikes` outliers at known indices.
// It returns the series and the set of anomalous indices.
func synthSeries(n, spikes int, seed int64) ([]float64, map[int]bool) {
	r := rand.New(rand.NewSource(seed))
	series := make([]float64, n)
	anomIdx := make(map[int]bool)
	for i := 0; i < n; i++ {
		base := 50 + 15*math.Sin(float64(i)/100.0) // slow drift, period ~628 events
		noise := r.NormFloat64() * 3.0             // sigma = 3
		series[i] = base + noise
	}
	for k := 0; k < spikes; k++ {
		idx := 200 + k*50 // well past the warm-up window
		series[idx] += 30 // +30 percentage points: a clear outlier (> 2σ)
		anomIdx[idx] = true
	}
	return series, anomIdx
}

// TestForecastAccuracy checks the spec requirement: the rolling-average
// forecast must be accurate (>70%) on synthetic data. Accuracy is defined
// as the share of steps where |forecast - actual| / actual < 20%.
func TestForecastAccuracy(t *testing.T) {
	series, _ := synthSeries(2000, 0, 42)
	eng := NewEngine(WindowSize, DefaultZThreshold)

	hits, total := 0, 0
	for i, v := range series {
		res := eng.Process(MetricEvent{Timestamp: time.Now(), CPU: v, RPS: 100})
		if i < WindowSize || i+1 >= len(series) { // full window + a next value to score against
			continue
		}
		total++
		next := series[i+1]
		if next == 0 {
			next = 1
		}
		// The forecast for the next value is the rolling mean (RollingAvgCPU).
		if math.Abs(next-res.RollingAvgCPU)/math.Abs(next) < 0.20 {
			hits++
		}
	}
	acc := float64(hits) / float64(total)
	t.Logf("forecast accuracy = %.2f%% (%d/%d)", acc*100, hits, total)
	if acc < 0.70 {
		t.Errorf("forecast accuracy %.2f%% < 70%%", acc*100)
	}
}

// TestAnomalyDetection checks detection recall on injected spikes.
func TestAnomalyDetection(t *testing.T) {
	const spikes = 20
	series, anomIdx := synthSeries(2000, spikes, 7)
	eng := NewEngine(WindowSize, DefaultZThreshold)

	tp, fn := 0, 0
	for i, v := range series {
		res := eng.Process(MetricEvent{Timestamp: time.Now(), CPU: v, RPS: 500})
		if !anomIdx[i] {
			continue
		}
		found := false
		for _, a := range res.Anomalies {
			if a.Field == "cpu" {
				found = true
			}
		}
		if found {
			tp++
		} else {
			fn++
		}
	}
	recall := float64(tp) / float64(spikes)
	t.Logf("detection recall = %.2f%% (%d/%d)", recall*100, tp, spikes)
	if recall < 0.70 {
		t.Errorf("detection recall %.2f%% < 70%%", recall*100)
	}
	if fn > 0 {
		t.Logf("missed %d injected spikes", fn)
	}
}

// TestFalsePositiveRate checks the spec requirement FP < 10% on clean data.
func TestFalsePositiveRate(t *testing.T) {
	series, _ := synthSeries(5000, 0, 99)
	eng := NewEngine(WindowSize, DefaultZThreshold)

	fp, evaluated := 0, 0
	for i, v := range series {
		res := eng.Process(MetricEvent{Timestamp: time.Now(), CPU: v, RPS: 500})
		if i < WindowSize { // window warm-up
			continue
		}
		evaluated++
		if len(res.Anomalies) > 0 {
			fp++
		}
	}
	fpRate := float64(fp) / float64(evaluated)
	t.Logf("false positive rate = %.2f%% (%d/%d)", fpRate*100, fp, evaluated)
	if fpRate >= 0.10 {
		t.Errorf("false positive rate %.2f%% >= 10%%", fpRate*100)
	}
}

// TestRollingWindow verifies window mechanics: capacity, FIFO eviction.
func TestRollingWindow(t *testing.T) {
	w := NewRollingWindow(5)
	for i := 1; i <= 7; i++ {
		w.Push(MetricEvent{CPU: float64(i)})
	}
	got := w.Snapshot()
	if len(got) != 5 {
		t.Fatalf("window len = %d, want 5", len(got))
	}
	if got[0].CPU != 3 || got[4].CPU != 7 {
		t.Fatalf("FIFO eviction broken: first=%v last=%v", got[0].CPU, got[4].CPU)
	}
	s := w.Stats()
	if s.Count != 5 || s.MeanCPU != 5 {
		t.Fatalf("stats = %+v, want count 5 mean 5", s)
	}
}

// BenchmarkProcess measures the cost of one analytics step (window 50).
func BenchmarkProcess(b *testing.B) {
	eng := NewEngine(WindowSize, DefaultZThreshold)
	r := rand.New(rand.NewSource(1))
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		eng.Process(MetricEvent{Timestamp: time.Now(), CPU: 50 + r.NormFloat64()*3, RPS: 500 + r.NormFloat64()*20})
	}
}
