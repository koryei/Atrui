package bus

import (
	"context"
	"errors"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// shortSocketPath returns a socket path under /tmp. macOS limits socket paths
// to about 104 bytes, and t.TempDir() is often longer than that.
func shortSocketPath(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp("/tmp", "ab")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	return filepath.Join(dir, "run.sock")
}

// serve starts a server with an "echo" handler and stops it after the test.
func serve(t *testing.T, path string) Server {
	t.Helper()
	srv, err := Listen(path)
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	srv.Handle("echo", func(_ context.Context, req Request) (string, error) {
		return strings.Join(req.Args, " ") + "|" + req.Ticket, nil
	})
	srv.Handle("fail", func(context.Context, Request) (string, error) {
		return "", errors.New("it broke")
	})
	srv.Handle("panic", func(context.Context, Request) (string, error) { panic("boom") })
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { srv.Serve(ctx); close(done) }()
	t.Cleanup(func() { cancel(); <-done })
	return srv
}

func call(t *testing.T, path string, req Request) Reply {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	reply, err := Call(ctx, path, req)
	if err != nil {
		t.Fatalf("call %q: %v", req.Op, err)
	}
	return reply
}

func TestSocketRoundTrip(t *testing.T) {
	path := shortSocketPath(t)
	serve(t, path)
	reply := call(t, path, Request{Op: "echo", Args: []string{"a", "b"}, Ticket: "T-7"})
	if !reply.OK || reply.Output != "a b|T-7" {
		t.Fatalf("reply = %+v", reply)
	}
}

func TestSocketIsPrivate(t *testing.T) {
	path := shortSocketPath(t)
	serve(t, path)
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if perm := info.Mode().Perm(); perm != 0o600 {
		t.Fatalf("socket mode = %o, want 600", perm)
	}
}

func TestHandlerErrorAndUnknownOp(t *testing.T) {
	path := shortSocketPath(t)
	serve(t, path)
	if r := call(t, path, Request{Op: "fail"}); r.OK || r.Error != "it broke" {
		t.Fatalf("failing handler reply = %+v", r)
	}
	r := call(t, path, Request{Op: "nope"})
	if r.OK || !strings.Contains(r.Error, ErrUnknownOp.Error()) {
		t.Fatalf("unknown op reply = %+v", r)
	}
}

func TestCallWithoutDaemon(t *testing.T) {
	_, err := Call(context.Background(), shortSocketPath(t), Request{Op: "echo"})
	if !errors.Is(err, ErrNoDaemon) {
		t.Fatalf("err = %v, want ErrNoDaemon", err)
	}
}

func TestStaleSocketIsReplaced(t *testing.T) {
	path := shortSocketPath(t)
	// A socket file left behind by a daemon that died: nothing listens on it.
	l, err := net.Listen("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	l.(*net.UnixListener).SetUnlinkOnClose(false)
	l.Close()
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("stale socket file missing: %v", err)
	}
	serve(t, path)
	if r := call(t, path, Request{Op: "echo"}); !r.OK {
		t.Fatalf("reply after replacing stale socket = %+v", r)
	}
}

func TestSecondDaemonIsRefused(t *testing.T) {
	path := shortSocketPath(t)
	serve(t, path)
	if _, err := Listen(path); err == nil {
		t.Fatal("a second daemon was allowed on a live socket")
	}
}

// TestHandlingTimeUnderOneMillisecond checks the daemon's own time for a
// trivial handler. Starting a process costs more; that is not measured here.
func TestHandlingTimeUnderOneMillisecond(t *testing.T) {
	path := shortSocketPath(t)
	serve(t, path)
	call(t, path, Request{Op: "echo"}) // warm up
	var worst int64
	for i := 0; i < 20; i++ {
		r := call(t, path, Request{Op: "echo", Args: []string{"x"}})
		worst = max(worst, r.TookMicros)
	}
	if worst >= 1000 {
		t.Fatalf("slowest handling time = %d µs, want under 1000", worst)
	}
}

func TestDefaultPathsHonourEnvironment(t *testing.T) {
	t.Setenv("ATRUI_SOCK", "/tmp/x.sock")
	t.Setenv("ATRUI_CONTROL_SOCK", "/tmp/x-control.sock")
	t.Setenv("ATRUI_BUS_DB", "/tmp/x.db")
	if p, _ := DefaultSocketPath(); p != "/tmp/x.sock" {
		t.Errorf("socket path = %q", p)
	}
	if p, _ := DefaultControlSocketPath(); p != "/tmp/x-control.sock" {
		t.Errorf("control socket path = %q", p)
	}
	if p, _ := DefaultLogPath(); p != "/tmp/x.db" {
		t.Errorf("log path = %q", p)
	}
}

// The owner's socket and the agents' socket must be different files even with
// no environment set. If they were the same, splitting the commands would
// change nothing: an agent could still reach screen.submit.
func TestTheAgentSocketAndTheControlSocketAreDifferentFiles(t *testing.T) {
	t.Setenv("ATRUI_SOCK", "")
	t.Setenv("ATRUI_CONTROL_SOCK", "")
	agent, err := DefaultSocketPath()
	if err != nil {
		t.Fatal(err)
	}
	control, err := DefaultControlSocketPath()
	if err != nil {
		t.Fatal(err)
	}
	if agent == control {
		t.Fatalf("both sockets are %q, want separate files", agent)
	}
	if filepath.Base(agent) != "agent.sock" || filepath.Base(control) != "control.sock" {
		t.Fatalf("sockets = %q and %q, want agent.sock and control.sock", agent, control)
	}
}

// One malformed request must not take the daemon down: a panic in a handler
// comes back as a failed reply, and the server keeps serving.
func TestAPanickingHandlerIsAnErrorReply(t *testing.T) {
	path := shortSocketPath(t)
	serve(t, path)

	reply := call(t, path, Request{Op: "panic"})
	if reply.OK || !strings.Contains(reply.Error, "boom") {
		t.Fatalf("reply = %+v, want a failed reply naming the panic", reply)
	}
	if next := call(t, path, Request{Op: "echo", Args: []string{"still"}}); !next.OK {
		t.Fatalf("after a panic: %+v", next)
	}
}
