package bus

import (
	"context"
	"sort"
	"sync"
	"time"
)

// SummariseLatency turns timings into a Latency. The percentiles are the value
// at that rank of the sorted timings (nearest rank), so p95 is a real timing
// that happened, never an average.
func SummariseLatency(samples []time.Duration) Latency {
	if len(samples) == 0 {
		return Latency{}
	}
	sorted := append([]time.Duration(nil), samples...)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i] < sorted[j] })
	rank := func(p float64) time.Duration {
		i := int(p*float64(len(sorted))+0.999999) - 1
		return sorted[min(max(i, 0), len(sorted)-1)]
	}
	return Latency{Samples: len(sorted), P50: rank(0.50), P95: rank(0.95), Max: sorted[len(sorted)-1]}
}

// MeasureLatency makes n probe round trips to the daemon on the socket at path
// and summarises how long they took, as the caller sees them: connecting,
// sending, waiting for the answer. The first trip warms the connection path
// and is not counted. It returns ErrNoDaemon when nothing is listening.
func MeasureLatency(ctx context.Context, path string, n int) (Latency, error) {
	timings, err := probeTimings(ctx, path, n)
	return SummariseLatency(timings), err
}

func probeTimings(ctx context.Context, path string, n int) ([]time.Duration, error) {
	if _, err := Call(ctx, path, Request{Op: OpProbe}); err != nil {
		return nil, err
	}
	timings := make([]time.Duration, 0, n)
	for i := 0; i < n && ctx.Err() == nil; i++ {
		start := time.Now()
		if _, err := Call(ctx, path, Request{Op: OpProbe}); err != nil {
			return timings, err
		}
		timings = append(timings, time.Since(start))
	}
	return timings, nil
}

// maxMonitorSamples is how many recent round trips a LatencyMonitor remembers.
const maxMonitorSamples = 200

// LatencyMonitor keeps watching how long the daemon's own socket takes, so the
// dashboard can show it live. It remembers the most recent round trips only.
type LatencyMonitor struct {
	mu      sync.Mutex
	samples []time.Duration
}

// NewLatencyMonitor returns an empty monitor.
func NewLatencyMonitor() *LatencyMonitor { return &LatencyMonitor{} }

// Run probes the socket at path, n round trips every interval, until ctx ends.
// A failed probe is skipped: a daemon cannot report on a socket it has lost.
func (m *LatencyMonitor) Run(ctx context.Context, path string, interval time.Duration, n int) {
	for {
		if timings, _ := probeTimings(ctx, path, n); len(timings) > 0 {
			m.add(timings)
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(interval):
		}
	}
}

func (m *LatencyMonitor) add(timings []time.Duration) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.samples = append(m.samples, timings...)
	if extra := len(m.samples) - maxMonitorSamples; extra > 0 {
		m.samples = m.samples[extra:]
	}
}

// Latency summarises the round trips remembered so far.
func (m *LatencyMonitor) Latency() Latency {
	m.mu.Lock()
	defer m.mu.Unlock()
	return SummariseLatency(m.samples)
}
