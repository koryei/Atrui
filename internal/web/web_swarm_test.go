package web

import (
	"bufio"
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakeSwarm is a swarm the test can change at will.
type fakeSwarm struct {
	mu       sync.Mutex
	view     SwarmView
	watchers []chan struct{}
}

func (f *fakeSwarm) Swarm() SwarmView {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.view
}

func (f *fakeSwarm) Watch() (<-chan struct{}, func()) {
	ch := make(chan struct{}, 1)
	f.mu.Lock()
	f.watchers = append(f.watchers, ch)
	f.mu.Unlock()
	return ch, func() {}
}

func (f *fakeSwarm) set(v SwarmView) {
	f.mu.Lock()
	f.view = v
	watchers := append([]chan struct{}(nil), f.watchers...)
	f.mu.Unlock()
	for _, ch := range watchers {
		select {
		case ch <- struct{}{}:
		default:
		}
	}
}

// readSwarm reads the next swarm message from an event stream.
func readSwarm(t *testing.T, r *bufio.Reader) SwarmView {
	t.Helper()
	for {
		line, err := r.ReadString('\n')
		if err != nil {
			t.Fatalf("stream ended: %v", err)
		}
		if data, ok := strings.CutPrefix(line, "data: "); ok {
			var v SwarmView
			if err := json.Unmarshal([]byte(data), &v); err != nil {
				t.Fatalf("bad message %q: %v", data, err)
			}
			return v
		}
	}
}

func startSwarmServer(t *testing.T, feed SwarmFeed) Server {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	srv, err := StartServerWith(ctx, "127.0.0.1:0", fakeProvider{}, Options{Swarm: feed})
	if err != nil {
		t.Fatal(err)
	}
	return srv
}

func TestSwarmStreamSendsTheViewAndThenEveryChange(t *testing.T) {
	feed := &fakeSwarm{view: SwarmView{Agents: []SwarmAgentView{{ID: "p/T-1", Name: "Worker T-1"}}}}
	srv := startSwarmServer(t, feed)

	resp, err := http.Get("http://" + srv.Addr() + "/api/swarm/stream")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if ct := resp.Header.Get("Content-Type"); !strings.HasPrefix(ct, "text/event-stream") {
		t.Fatalf("content type = %q", ct)
	}
	reader := bufio.NewReader(resp.Body)

	if first := readSwarm(t, reader); len(first.Agents) != 1 || first.Agents[0].Name != "Worker T-1" {
		t.Fatalf("first message = %+v", first)
	}
	feed.set(SwarmView{Agents: []SwarmAgentView{{ID: "p/T-1"}, {ID: "p/T-2"}}})
	if next := readSwarm(t, reader); len(next.Agents) != 2 {
		t.Fatalf("after a change = %+v", next)
	}
}

func TestSwarmStreamIsNotFoundWithoutAFeed(t *testing.T) {
	srv := startTestServer(t, fakeProvider{})
	resp, _ := get(t, "http://"+srv.Addr()+"/api/swarm/stream")
	if resp.StatusCode != http.StatusNotFound {
		t.Errorf("status = %d, want 404", resp.StatusCode)
	}
}

func TestShuttingDownEndsOpenStreams(t *testing.T) {
	srv := startSwarmServer(t, &fakeSwarm{})
	resp, err := http.Get("http://" + srv.Addr() + "/api/swarm/stream")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	readSwarm(t, bufio.NewReader(resp.Body))

	done := make(chan error, 1)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		done <- srv.Shutdown(ctx)
	}()
	select {
	case err := <-done:
		if err != nil {
			t.Errorf("shutdown: %v", err)
		}
		// Stopping twice (the program does, once by itself and once on exit)
		// must be harmless.
		if err := srv.Shutdown(context.Background()); err != nil {
			t.Errorf("second shutdown: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("shutdown hung on an open stream")
	}
}

// The shell gives every view an address, so the swarm view can be linked to.
// The swarm view's own markup is checked where that view lives.
func TestTheShellHasAnAddressForEveryView(t *testing.T) {
	srv := startTestServer(t, fakeProvider{})
	_, page := get(t, "http://"+srv.Addr()+"/")
	for _, want := range []string{`id="rail"`, `id="main"`, `id="inspector"`, `id="composer"`, `id="header"`} {
		if !strings.Contains(page, want) {
			t.Errorf("the shell is missing %q", want)
		}
	}
	_, app := get(t, "http://"+srv.Addr()+"/static/app.js")
	for _, want := range []string{`"/swarm"`, `"/spend"`, `"/settings"`} {
		if !strings.Contains(app, want) {
			t.Errorf("the shell has no route %q", want)
		}
	}
}

func TestStatusCarriesTheSwarmToo(t *testing.T) {
	srv := startTestServer(t, fakeProvider{status: Status{Swarm: SwarmView{Agents: []SwarmAgentView{{ID: "p/T-1", Model: "Sol"}}}}})
	_, body := get(t, "http://"+srv.Addr()+"/api/status")
	var got Status
	if err := json.Unmarshal([]byte(body), &got); err != nil || len(got.Swarm.Agents) != 1 || got.Swarm.Agents[0].Model != "Sol" {
		t.Errorf("swarm in status = %+v (%v)", got.Swarm, err)
	}
}
