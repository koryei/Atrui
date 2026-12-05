package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/koryei/atrui/internal/bus"
)

func shortSock(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp("/tmp", "as")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	return filepath.Join(dir, "run.sock")
}

func TestTheLatencyLineIsWrittenInFixedDecimals(t *testing.T) {
	l := bus.Latency{Samples: 30, P50: 24 * time.Microsecond, P95: 74 * time.Microsecond}
	got := describeLatency(l)
	for _, want := range []string{"p50 0.024 ms", "p95 0.074 ms", "30 round trips", "inside the 0.5 ms promise"} {
		if !strings.Contains(got, want) {
			t.Errorf("%q lacks %q", got, want)
		}
	}
	slow := describeLatency(bus.Latency{Samples: 3, P50: time.Millisecond, P95: 2 * time.Millisecond})
	if !strings.Contains(slow, "slower than the 0.5 ms promise") {
		t.Errorf("a slow socket must say so: %q", slow)
	}
}

func TestTheDashboardGetsNoSpeedUntilSomethingWasMeasured(t *testing.T) {
	if ipcView(nil) != nil || ipcView(bus.NewLatencyMonitor()) != nil {
		t.Fatal("an unmeasured socket must produce no figures")
	}
}

func TestStatusMeasuresARunningDaemonLive(t *testing.T) {
	sock := shortSock(t)
	srv, err := bus.Listen(sock)
	if err != nil {
		t.Fatal(err)
	}
	ctx, stop := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { srv.Serve(ctx); close(done) }()
	defer func() { stop(); <-done }()

	var out bytes.Buffer
	printIPCSummary(&out, sock)

	if got := out.String(); !strings.HasPrefix(got, "IPC:     p50 ") || !strings.Contains(got, "30 round trips") {
		t.Fatalf("status said %q", got)
	}
}

func TestStatusSaysSoWhenNoDaemonIsRunning(t *testing.T) {
	var out bytes.Buffer
	printIPCSummary(&out, filepath.Join(os.TempDir(), "atrui-nobody-home.sock"))
	if !strings.Contains(out.String(), "not running") {
		t.Fatalf("status said %q", out.String())
	}
}

func TestTheDashboardFiguresComeFromTheMonitor(t *testing.T) {
	sock := shortSock(t)
	srv, err := bus.Listen(sock)
	if err != nil {
		t.Fatal(err)
	}
	ctx, stop := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { srv.Serve(ctx); close(done) }()
	defer func() { stop(); <-done }()
	m := bus.NewLatencyMonitor()
	mctx, mstop := context.WithTimeout(ctx, 150*time.Millisecond)
	defer mstop()
	m.Run(mctx, sock, 20*time.Millisecond, 5)

	v := ipcView(m)

	if v == nil || v.Samples == 0 || v.P50Micros <= 0 || v.P95Micros < v.P50Micros {
		t.Fatalf("view = %+v", v)
	}
}
