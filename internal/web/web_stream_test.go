package web

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

// countingProvider is a StatusProvider that counts how often it was asked.
type countingProvider struct {
	mu    sync.Mutex
	calls int
}

func (p *countingProvider) Status(context.Context) (Status, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.calls++
	return Status{GeneratedAt: time.Unix(1_700_000_000, 0)}, nil
}

func (p *countingProvider) count() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.calls
}

// signalFeed is a StatusFeed whose changes the test sends by hand.
type signalFeed struct{ ch chan struct{} }

func newSignalFeed(buffer int) *signalFeed { return &signalFeed{ch: make(chan struct{}, buffer)} }

func (f *signalFeed) Watch() (<-chan struct{}, func()) { return f.ch, func() {} }

func (f *signalFeed) ping() { f.ch <- struct{}{} }

// streamWriter collects what the handler writes, thread-safely.
type streamWriter struct {
	mu      sync.Mutex
	buf     strings.Builder
	flushes int
}

func (w *streamWriter) Header() http.Header { return http.Header{} }

func (w *streamWriter) Write(b []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.buf.Write(b)
}

func (w *streamWriter) WriteHeader(int) {}

func (w *streamWriter) Flush() {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.flushes++
}

// frames are the events written so far, without the trailing blank line.
func (w *streamWriter) frames() []string {
	w.mu.Lock()
	defer w.mu.Unlock()
	raw := strings.TrimSpace(w.buf.String())
	if raw == "" {
		return nil
	}
	return strings.Split(raw, "\n\n")
}

// streamRun is one stream handler running in the background.
type streamRun struct {
	provider *countingProvider
	feed     *signalFeed
	writer   *streamWriter
	stop     context.CancelFunc
	done     chan struct{}
}

func startStreamRun(t *testing.T) *streamRun {
	t.Helper()
	ctx, stop := context.WithCancel(context.Background())
	run := &streamRun{
		provider: &countingProvider{},
		feed:     newSignalFeed(8),
		writer:   &streamWriter{},
		stop:     stop,
		done:     make(chan struct{}),
	}
	req := httptest.NewRequest(http.MethodGet, "/api/stream", nil).WithContext(ctx)
	go func() {
		defer close(run.done)
		serveStream(run.writer, req, run.provider, run.feed, nil)
	}()
	t.Cleanup(func() {
		stop()
		<-run.done
	})
	return run
}

// waitUntil polls until ok, so the tests never depend on a sleep being long
// enough for work that has no deadline of its own.
func waitUntil(t *testing.T, what string, ok func() bool) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if ok() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}

func TestStreamSendsAFullFrameFirst(t *testing.T) {
	run := startStreamRun(t)

	waitUntil(t, "the first frame", func() bool { return len(run.writer.frames()) == 1 })
	frame := run.writer.frames()[0]
	if !strings.HasPrefix(frame, "data: ") {
		t.Fatalf("frame = %q, want a data line", frame)
	}
	var status Status
	if err := json.Unmarshal([]byte(strings.TrimPrefix(frame, "data: ")), &status); err != nil {
		t.Fatalf("the first frame is not a whole Status: %v (%q)", err, frame)
	}
	if run.provider.count() != 1 {
		t.Errorf("provider asked %d times for the first frame, want 1", run.provider.count())
	}
}

func TestStreamSendsOneFramePerChangeSignal(t *testing.T) {
	run := startStreamRun(t)
	waitUntil(t, "the first frame", func() bool { return len(run.writer.frames()) == 1 })

	run.feed.ping()

	waitUntil(t, "the frame the change caused", func() bool { return len(run.writer.frames()) == 2 })
	if run.provider.count() != 2 {
		t.Errorf("provider asked %d times, want 2", run.provider.count())
	}
}

func TestStreamCoalescesBursts(t *testing.T) {
	run := startStreamRun(t)
	waitUntil(t, "the first frame", func() bool { return len(run.writer.frames()) == 1 })

	for i := 0; i < 5; i++ {
		run.feed.ping()
	}
	waitUntil(t, "one frame for the burst", func() bool { return len(run.writer.frames()) == 2 })

	// Five changes inside the window are one frame, not five.
	time.Sleep(400 * time.Millisecond)
	if got := len(run.writer.frames()); got != 2 {
		t.Errorf("%d frames after a burst of 5, want 2", got)
	}
}

func TestStreamIgnoresAWriteAfterTheClientLeaves(t *testing.T) {
	run := startStreamRun(t)
	waitUntil(t, "the first frame", func() bool { return len(run.writer.frames()) == 1 })

	run.stop()
	<-run.done
	run.feed.ping()
	time.Sleep(350 * time.Millisecond)

	if got := len(run.writer.frames()); got != 1 {
		t.Errorf("%d frames after the client left, want the first one only", got)
	}
	if got := run.provider.count(); got != 1 {
		t.Errorf("provider asked %d times after the client left, want 1", got)
	}
}
