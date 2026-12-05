package main

import (
	"context"
	"fmt"
	"io"
	"time"

	"github.com/koryei/atrui/internal/bus"
	"github.com/koryei/atrui/internal/web"
)

const (
	// ipcProbeEvery is how often the daemon times its own socket, and
	// ipcProbeRoundTrips how many round trips it makes each time. Together
	// they cost well under a millisecond of work every few seconds.
	ipcProbeEvery      = 5 * time.Second
	ipcProbeRoundTrips = 10
	// statusProbeRoundTrips is how many round trips `atrui status` makes.
	statusProbeRoundTrips = 30
)

// ipcView turns the monitor's figures into what the dashboard shows. It is nil
// until something has been measured, so the dashboard shows nothing rather than
// an invented number.
func ipcView(m *bus.LatencyMonitor) *web.IPCView {
	if m == nil {
		return nil
	}
	l := m.Latency()
	if l.Samples == 0 {
		return nil
	}
	return &web.IPCView{
		Samples:      l.Samples,
		P50Micros:    micros(l.P50),
		P95Micros:    micros(l.P95),
		WithinBudget: l.WithinBudget(),
	}
}

func micros(d time.Duration) float64 { return float64(d.Nanoseconds()) / 1000 }

// formatMillis writes a timing in milliseconds with a fixed three decimals, so
// columns of timings line up.
func formatMillis(d time.Duration) string {
	return fmt.Sprintf("%.3f ms", float64(d.Nanoseconds())/1e6)
}

// describeLatency is the one-line answer to "how fast is the socket?".
func describeLatency(l bus.Latency) string {
	verdict := "inside the 0.5 ms promise"
	if !l.WithinBudget() {
		verdict = "slower than the 0.5 ms promise"
	}
	return fmt.Sprintf("p50 %s · p95 %s (%d round trips, %s)", formatMillis(l.P50), formatMillis(l.P95), l.Samples, verdict)
}

// printIPCSummary shows how fast the running daemon answers, measured now. With
// no daemon it says so instead of guessing.
func printIPCSummary(w io.Writer, sock string) {
	if sock == "" {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	l, err := bus.MeasureLatency(ctx, sock, statusProbeRoundTrips)
	switch {
	case err != nil || l.Samples == 0:
		fmt.Fprintln(w, "IPC:     the daemon is not running, so there is nothing to measure")
	default:
		fmt.Fprintf(w, "IPC:     %s\n", describeLatency(l))
	}
}
