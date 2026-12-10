package bus

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"sync"
	"syscall"
	"time"
)

// The wire format is as plain as possible: the client sends one JSON object on
// one line, the server answers with one JSON object on one line, and the
// connection closes. No framing library, nothing to get out of step.

const (
	// socketEnv lets a person or a test point every agent command at another
	// socket; controlSocketEnv does the same for the owner-only socket.
	socketEnv        = "ATRUI_SOCK"
	controlSocketEnv = "ATRUI_CONTROL_SOCK"

	maxRequestBytes = 1 << 20 // a request line may not be bigger than this
	maxReplyBytes   = 4 << 20 // and a reply may not be bigger than this
	ioDeadline      = 5 * time.Second
	// handlerTimeout is the longest one request may keep the daemon busy; a
	// handler that ignores its context can still overrun it, but the reply
	// and the handler slot are given up at this point.
	handlerTimeout = 2 * time.Minute
	// maxSocketHandlers bounds how many connections are answered at once, so
	// a flood of local requests cannot start an unbounded number of
	// goroutines inside the daemon.
	maxSocketHandlers = 64
)

// DefaultSocketPath is where agents reach the daemon: $ATRUI_SOCK when set,
// otherwise ~/.atrui/agent.sock.
func DefaultSocketPath() (string, error) { return socketPath(socketEnv, "agent.sock") }

// DefaultControlSocketPath is where an attached screen reaches the daemon:
// $ATRUI_CONTROL_SOCK when set, otherwise ~/.atrui/control.sock. Agents are
// never told this path, so they cannot invoke the owner-only operations.
func DefaultControlSocketPath() (string, error) { return socketPath(controlSocketEnv, "control.sock") }

func socketPath(env, name string) (string, error) {
	if p := os.Getenv(env); p != "" {
		return p, nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("find the home folder for the socket: %w", err)
	}
	return filepath.Join(home, ".atrui", name), nil
}

// DefaultLogPath is where the event log lives: $ATRUI_BUS_DB when set,
// otherwise ~/.atrui/bus.db.
func DefaultLogPath() (string, error) {
	if p := os.Getenv("ATRUI_BUS_DB"); p != "" {
		return p, nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("find the home folder for the event log: %w", err)
	}
	return filepath.Join(home, ".atrui", "bus.db"), nil
}

type socketServer struct {
	path     string
	listener net.Listener
	sem      chan struct{} // bounds the connections answered at once

	mu       sync.RWMutex
	handlers map[string]Handler
	closeOne sync.Once
}

// Listen starts listening on the socket file at path. If a stale file from a
// daemon that died is there it is replaced; if a live daemon answers on it,
// Listen refuses, because two daemons would split the work.
func Listen(path string) (Server, error) {
	if err := privateDir(filepath.Dir(path)); err != nil {
		return nil, fmt.Errorf("create the socket folder: %w", err)
	}
	if err := clearStaleSocket(path); err != nil {
		return nil, err
	}
	l, err := net.Listen("unix", path)
	if err != nil {
		return nil, fmt.Errorf("listen on %s: %w", path, err)
	}
	if err := os.Chmod(path, 0o600); err != nil {
		l.Close()
		return nil, fmt.Errorf("make the socket private: %w", err)
	}
	s := &socketServer{path: path, listener: l, handlers: map[string]Handler{}, sem: make(chan struct{}, maxSocketHandlers)}
	s.Handle(OpProbe, func(context.Context, Request) (string, error) { return "ok", nil })
	return s, nil
}

// privateDir makes the socket's folder owner-only. A folder Atrui creates is
// made 0700 outright; a folder that already exists is tightened only when it
// is Atrui's own .atrui folder, never a shared one such as /tmp that a custom
// ATRUI_SOCK might point into.
func privateDir(dir string) error {
	if _, err := os.Stat(dir); errors.Is(err, os.ErrNotExist) {
		return os.MkdirAll(dir, 0o700)
	} else if err != nil {
		return err
	}
	if filepath.Base(dir) == ".atrui" {
		return os.Chmod(dir, 0o700)
	}
	return nil
}

// clearStaleSocket removes a leftover socket file, unless something is alive on it.
func clearStaleSocket(path string) error {
	if _, err := os.Lstat(path); errors.Is(err, os.ErrNotExist) {
		return nil
	}
	conn, err := net.DialTimeout("unix", path, 300*time.Millisecond)
	if err == nil {
		conn.Close()
		return fmt.Errorf("another Atrui is already running on %s", path)
	}
	if err := os.Remove(path); err != nil {
		return fmt.Errorf("remove the old socket %s: %w", path, err)
	}
	return nil
}

func (s *socketServer) Handle(op string, h Handler) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.handlers[op] = h
}

func (s *socketServer) Path() string { return s.path }

func (s *socketServer) Serve(ctx context.Context) error {
	go func() {
		<-ctx.Done()
		s.Close()
	}()
	var wg sync.WaitGroup
	defer wg.Wait()
	for {
		conn, err := s.listener.Accept()
		if err != nil {
			if errors.Is(err, net.ErrClosed) {
				return nil
			}
			return err
		}
		s.sem <- struct{}{} // wait for a handler slot before starting another
		wg.Add(1)
		go func() {
			defer wg.Done()
			defer func() { <-s.sem }()
			s.serveConn(ctx, conn)
		}()
	}
}

func (s *socketServer) Close() error {
	var err error
	s.closeOne.Do(func() {
		err = s.listener.Close()
		os.Remove(s.path)
	})
	return err
}

// serveConn reads one request, answers it and hangs up. A connection from a
// different user is refused before anything is read from it: the socket file
// is mode 0600 already, but a socket handed a path someone else can reach
// (a custom ATRUI_SOCK in a shared folder) must still be safe.
func (s *socketServer) serveConn(ctx context.Context, conn net.Conn) {
	defer conn.Close()
	if uid, ok := peerUID(conn); ok && uid != uint32(os.Getuid()) {
		writeReply(conn, Reply{Error: "only the user who started Atrui may talk to it"})
		return
	}
	conn.SetDeadline(time.Now().Add(ioDeadline))

	line, err := bufio.NewReaderSize(io.LimitReader(conn, maxRequestBytes), 64<<10).ReadBytes('\n')
	if err != nil && len(line) == 0 {
		return
	}
	var req Request
	if err := json.Unmarshal(line, &req); err != nil {
		writeReply(conn, Reply{Error: "that was not a valid request: " + err.Error()})
		return
	}

	s.mu.RLock()
	h, ok := s.handlers[req.Op]
	s.mu.RUnlock()
	if !ok {
		writeReply(conn, Reply{Error: fmt.Sprintf("%v: %q", ErrUnknownOp, req.Op)})
		return
	}

	// A handler such as "ping --ask" may legitimately take a while, so the
	// short deadline only covers reading the request; the handler gets its own
	// longer timeout so one stuck request cannot hold a slot forever.
	conn.SetDeadline(time.Time{})
	start := time.Now()
	hctx, cancel := context.WithTimeout(ctx, handlerTimeout)
	out, err := safeHandle(hctx, h, req)
	cancel()
	reply := Reply{OK: err == nil, Output: out, TookMicros: time.Since(start).Microseconds()}
	if err != nil {
		reply.Error = err.Error()
	}
	conn.SetWriteDeadline(time.Now().Add(ioDeadline))
	writeReply(conn, reply)
}

// safeHandle runs one handler, turning a panic into an error: one malformed
// request must not take the whole daemon down with every project and worker in
// it (net/http gives its handlers the same protection).
func safeHandle(ctx context.Context, h Handler, req Request) (out string, err error) {
	defer func() {
		if p := recover(); p != nil {
			err = fmt.Errorf("the %q command failed: %v", req.Op, p)
		}
	}()
	return h(ctx, req)
}

func writeReply(conn net.Conn, r Reply) {
	raw, _ := json.Marshal(r)
	conn.Write(append(raw, '\n'))
}

// peerUID reports which user is on the other end of a socket connection. The
// second result is false on platforms that cannot say (Windows) or when the
// kernel will not tell, in which case the file permissions are all there is.
func peerUID(conn net.Conn) (uint32, bool) {
	uc, ok := conn.(*net.UnixConn)
	if !ok {
		return 0, false
	}
	raw, err := uc.SyscallConn()
	if err != nil {
		return 0, false
	}
	var (
		uid   uint32
		found bool
	)
	if err := raw.Control(func(fd uintptr) {
		if u, err := peerCredUID(int(fd)); err == nil {
			uid, found = u, true
		}
	}); err != nil {
		return 0, false
	}
	return uid, found
}

// Call sends one request to the daemon on the socket at path and waits for the
// reply, until ctx ends. It returns ErrNoDaemon when nothing is listening.
func Call(ctx context.Context, path string, req Request) (Reply, error) {
	var d net.Dialer
	conn, err := d.DialContext(ctx, "unix", path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) || errors.Is(err, syscall.ECONNREFUSED) {
			return Reply{}, ErrNoDaemon
		}
		return Reply{}, fmt.Errorf("reach the daemon: %w", err)
	}
	defer conn.Close()
	if deadline, ok := ctx.Deadline(); ok {
		conn.SetDeadline(deadline)
	}
	// Closing the connection is what makes a cancelled ctx stop a blocked read.
	stop := context.AfterFunc(ctx, func() { conn.Close() })
	defer stop()

	raw, err := json.Marshal(req)
	if err != nil {
		return Reply{}, err
	}
	if _, err := conn.Write(append(raw, '\n')); err != nil {
		return Reply{}, fmt.Errorf("send the request: %w", err)
	}
	line, err := bufio.NewReaderSize(io.LimitReader(conn, maxReplyBytes), 64<<10).ReadBytes('\n')
	if err != nil && len(line) == 0 {
		if ctx.Err() != nil {
			return Reply{}, ctx.Err()
		}
		return Reply{}, fmt.Errorf("read the reply: %w", err)
	}
	var reply Reply
	if err := json.Unmarshal(line, &reply); err != nil {
		return Reply{}, fmt.Errorf("the daemon's reply was not understood: %w", err)
	}
	return reply, nil
}
