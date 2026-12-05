package bus

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func ms(n int) time.Duration { return time.Duration(n) * time.Millisecond }

func TestPercentilesAreRealTimingsFromTheSortedList(t *testing.T) {
	var samples []time.Duration
	for i := 100; i >= 1; i-- { // out of order on purpose
		samples = append(samples, ms(i))
	}

	got := SummariseLatency(samples)

	if got.Samples != 100 || got.P50 != ms(50) || got.P95 != ms(95) || got.Max != ms(100) {
		t.Fatalf("got %+v, want p50 50ms, p95 95ms, max 100ms", got)
	}
	if samples[0] != ms(100) {
		t.Error("the caller's list was reordered")
	}
}

func TestOneSampleIsEveryPercentile(t *testing.T) {
	got := SummariseLatency([]time.Duration{ms(7)})
	if got.P50 != ms(7) || got.P95 != ms(7) || got.Max != ms(7) {
		t.Fatalf("got %+v", got)
	}
}

func TestNothingMeasuredIsNotWithinBudget(t *testing.T) {
	if (Latency{}).WithinBudget() || SummariseLatency(nil).Samples != 0 {
		t.Fatal("an unmeasured latency must not claim to meet the promise")
	}
	if !(Latency{Samples: 1, P95: LatencyBudget - 1}).WithinBudget() || (Latency{Samples: 1, P95: LatencyBudget}).WithinBudget() {
		t.Fatal("the budget is strictly under half a millisecond")
	}
}

func TestEveryServerAnswersTheProbeByItself(t *testing.T) {
	path := shortSocketPath(t)
	serve(t, path)

	reply := call(t, path, Request{Op: OpProbe})

	if !reply.OK || reply.Output != "ok" {
		t.Fatalf("reply = %+v", reply)
	}
}

func TestMeasuringTheLatencyOfARunningDaemon(t *testing.T) {
	path := shortSocketPath(t)
	serve(t, path)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	got, err := MeasureLatency(ctx, path, 20)

	if err != nil || got.Samples != 20 || got.P50 <= 0 || got.P95 < got.P50 {
		t.Fatalf("got %+v, err %v", got, err)
	}
}

func TestMeasuringWithNoDaemonSaysSo(t *testing.T) {
	_, err := MeasureLatency(context.Background(), filepath.Join(os.TempDir(), "atrui-no-such.sock"), 5)
	if err != ErrNoDaemon {
		t.Fatalf("err = %v, want ErrNoDaemon", err)
	}
}

func TestTheMonitorRemembersOnlyRecentRoundTrips(t *testing.T) {
	m := NewLatencyMonitor()
	slow := make([]time.Duration, maxMonitorSamples)
	for i := range slow {
		slow[i] = ms(9)
	}
	m.add(slow)
	m.add([]time.Duration{ms(1), ms(1)})

	got := m.Latency()

	if got.Samples != maxMonitorSamples || got.Max != ms(9) {
		t.Fatalf("got %+v", got)
	}
	m.add(slow)
	if m.Latency().P50 != ms(9) {
		t.Fatal("old samples were not pushed out")
	}
}

func TestTheMonitorWatchesTheSocketUntilStopped(t *testing.T) {
	path := shortSocketPath(t)
	serve(t, path)
	m := NewLatencyMonitor()
	ctx, stop := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { m.Run(ctx, path, 5*time.Millisecond, 5); close(done) }()

	deadline := time.Now().Add(5 * time.Second)
	for m.Latency().Samples < 10 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	stop()
	<-done

	if m.Latency().Samples < 10 {
		t.Fatalf("the monitor measured %+v", m.Latency())
	}
}

// The promise: a round trip over the local socket takes under half a
// millisecond. It is measured with a few attempts, so one busy moment on a
// shared machine cannot fail it, and it is skipped under -race, which slows
// everything down several times over and says nothing about the real program.
func TestARoundTripOverTheSocketIsUnderHalfAMillisecond(t *testing.T) {
	if raceDetectorOn || testing.Short() {
		t.Skip("speed is only checked without -race and -short")
	}
	path := shortSocketPath(t)
	serve(t, path)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	var best Latency
	for attempt := 0; attempt < 3; attempt++ {
		got, err := MeasureLatency(ctx, path, 1000)
		if err != nil {
			t.Fatal(err)
		}
		if best.Samples == 0 || got.P95 < best.P95 {
			best = got
		}
		if got.WithinBudget() && got.P50 < LatencyBudget {
			t.Logf("p50 %v, p95 %v, max %v over %d round trips", got.P50, got.P95, got.Max, got.Samples)
			return
		}
	}
	t.Fatalf("p50 %v, p95 %v: over the %v budget in all attempts", best.P50, best.P95, LatencyBudget)
}

// BenchmarkSocketIPC times whole round trips: connect, send a request, wait for
// the answer, hang up. Run it with: go test -bench SocketIPC ./internal/bus
func BenchmarkSocketIPC(b *testing.B) {
	dir, err := os.MkdirTemp("/tmp", "ab")
	if err != nil {
		b.Fatal(err)
	}
	defer os.RemoveAll(dir)
	path := filepath.Join(dir, "run.sock")
	srv, err := Listen(path)
	if err != nil {
		b.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { srv.Serve(ctx); close(done) }()
	defer func() { cancel(); <-done }()

	timings := make([]time.Duration, 0, 1<<16)
	b.ResetTimer()
	for b.Loop() {
		start := time.Now()
		if _, err := Call(ctx, path, Request{Op: OpProbe}); err != nil {
			b.Fatal(err)
		}
		timings = append(timings, time.Since(start))
	}
	b.StopTimer()

	got := SummariseLatency(timings)
	b.ReportMetric(float64(got.P50.Microseconds()), "p50-µs")
	b.ReportMetric(float64(got.P95.Microseconds()), "p95-µs")
	if !raceDetectorOn && len(timings) >= 100 && !got.WithinBudget() {
		b.Fatalf("p95 is %v: a socket round trip must stay under %v", got.P95, LatencyBudget)
	}
}
