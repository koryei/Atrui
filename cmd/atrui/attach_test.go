package main

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/koryei/atrui/internal/bus"
	"github.com/koryei/atrui/internal/projects"
	"github.com/koryei/atrui/internal/web"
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

// screenServer starts a real socket server answering the four screen
// operations, so the attached screen is tested against the same wire the
// daemon uses rather than against a stand-in.
func screenServer(t *testing.T) string {
	t.Helper()
	sock := shortSocketPath(t)
	srv, err := bus.Listen(sock)
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	go srv.Serve(ctx)
	t.Cleanup(func() { srv.Close() })

	srv.Handle(opStatus, func(context.Context, bus.Request) (string, error) {
		raw, err := json.Marshal(web.Status{
			Projects: []web.ProjectView{{Name: "shop", Path: "/code/shop"}},
			Threads:  []web.ThreadView{{ID: "g1", Title: "Add sign-in", Project: "shop"}},
		})
		return string(raw), err
	})
	srv.Handle(opSubmit, func(_ context.Context, req bus.Request) (string, error) {
		line := req.Params["line"]
		if line == "" {
			return "", errors.New("nothing was typed")
		}
		return "did " + line, nil
	})
	srv.Handle(opFiles, func(context.Context, bus.Request) (string, error) {
		return "main.go\ninternal/tui/impl_view.go", nil
	})
	srv.Handle(opDiff, func(_ context.Context, req bus.Request) (string, error) {
		return "diff for " + strings.Join(req.Args, ","), nil
	})
	srv.Handle(opRollback, func(_ context.Context, req bus.Request) (string, error) {
		return "undid " + strings.Join(req.Args, " by "), nil
	})
	srv.Handle(opShip, func(_ context.Context, req bus.Request) (string, error) {
		return "shipped " + strings.Join(req.Args, " by "), nil
	})
	return sock
}

// The attached screen reads the same status the dashboard is served.
func TestAnAttachedScreenReadsTheDaemonsStatus(t *testing.T) {
	src := socketSource{sock: screenServer(t)}
	status, err := src.Snapshot(context.Background())
	if err != nil {
		t.Fatalf("snapshot: %v", err)
	}
	if len(status.Projects) != 1 || status.Projects[0].Name != "shop" {
		t.Fatalf("projects = %+v", status.Projects)
	}
	if status.Projects[0].Path != "/code/shop" {
		t.Errorf("the folder did not survive the wire: %q", status.Projects[0].Path)
	}
	if len(status.Threads) != 1 || status.Threads[0].Title != "Add sign-in" {
		t.Errorf("goals = %+v", status.Threads)
	}
}

// A typed line travels whole, so a goal keeps its shape instead of being cut
// into words.
func TestAnAttachedScreenSendsTheWholeLine(t *testing.T) {
	src := socketSource{sock: screenServer(t)}
	got, err := src.Submit(context.Background(), "say @shop add a dark mode toggle")
	if err != nil {
		t.Fatalf("submit: %v", err)
	}
	if got != "did say @shop add a dark mode toggle" {
		t.Errorf("the daemon received %q", got)
	}
}

// The @ picker and the diff view work through the socket too, so an attached
// screen is as capable as one inside the daemon.
func TestAnAttachedScreenListsFilesAndReadsDiffs(t *testing.T) {
	src := socketSource{sock: screenServer(t)}
	files, err := src.Files(context.Background())
	if err != nil {
		t.Fatalf("files: %v", err)
	}
	if len(files) != 2 || files[1] != "internal/tui/impl_view.go" {
		t.Errorf("files = %v", files)
	}
	diff, err := src.Diff(context.Background(), "abc123")
	if err != nil {
		t.Fatalf("diff: %v", err)
	}
	if diff != "diff for abc123" {
		t.Errorf("diff = %q", diff)
	}
}

// A goal can be undone from an attached screen: the screen asks the daemon, so
// the repository is only ever changed by the process that owns it.
func TestAnAttachedScreenUndoesAndShipsAGoalThroughTheDaemon(t *testing.T) {
	src := socketSource{sock: screenServer(t)}

	answer, err := src.RollbackGoal(context.Background(), "g1", "you")
	if err != nil {
		t.Fatalf("rollback: %v", err)
	}
	if answer != "undid g1 by you" {
		t.Errorf("rollback answered %q", answer)
	}

	answer, err = src.ShipGoal(context.Background(), "g1", "you")
	if err != nil {
		t.Fatalf("ship: %v", err)
	}
	if answer != "shipped g1 by you" {
		t.Errorf("ship answered %q", answer)
	}
}

// A daemon that cannot act reports why instead of claiming the goal was undone.
func TestAFailedGoalActionIsReported(t *testing.T) {
	sock := shortSocketPath(t)
	srv, err := bus.Listen(sock)
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	go srv.Serve(ctx)
	t.Cleanup(func() { srv.Close() })
	srv.Handle(opRollback, func(context.Context, bus.Request) (string, error) {
		return "", errors.New("later changes build on this goal, so it cannot be undone cleanly")
	})

	src := socketSource{sock: sock}
	_, err = src.RollbackGoal(context.Background(), "g1", "you")
	if err == nil || !strings.Contains(err.Error(), "cannot be undone cleanly") {
		t.Errorf("err = %v, want the daemon's reason", err)
	}
}

// An attached screen keeps the look in the file the daemon reads, so a choice
// made in one screen is the choice the next one opens with.
func TestAnAttachedScreenSharesItsLookWithTheDaemon(t *testing.T) {
	t.Setenv("ATRUI_HOME", t.TempDir())
	src := socketSource{}

	if err := src.SavePreferences("braille", "Slant"); err != nil {
		t.Fatalf("save: %v", err)
	}
	look, font := src.Preferences()
	if look != "braille" || font != "Slant" {
		t.Errorf("the screen reads back %q/%q", look, font)
	}
	// The screen inside the daemon reads the same choice.
	daemonLook, daemonFont := (&fleet{}).Preferences()
	if daemonLook != "braille" || daemonFont != "Slant" {
		t.Errorf("the daemon's screen reads %q/%q, want the same choice", daemonLook, daemonFont)
	}
}

// An action that names no goal is refused, rather than acting on whichever goal
// happened to come first.
func TestAScreenActionNeedsTheGoalItActsOn(t *testing.T) {
	if _, _, err := goalAndWho(bus.Request{Op: opRollback}, opRollback); err == nil {
		t.Error("an action without a goal was accepted")
	}
	goal, by, err := goalAndWho(bus.Request{Args: []string{" g1 ", "you"}}, opRollback)
	if err != nil || goal != "g1" || by != "you" {
		t.Errorf("goal = %q, by = %q, err = %v", goal, by, err)
	}
}

// A daemon that answers is attached to; a socket nobody is listening on is not,
// which is what lets a fresh daemon start in that case.
func TestAttachingOnlyHappensWhenADaemonAnswers(t *testing.T) {
	if daemonAnswers(context.Background(), filepath.Join(t.TempDir(), "nothing.sock")) {
		t.Error("a socket with nothing on it was treated as a running daemon")
	}
	sock := screenServer(t)
	if !daemonAnswers(context.Background(), sock) {
		t.Error("a running daemon was not recognised")
	}
	attached, err := attachToRunning(context.Background(), filepath.Join(t.TempDir(), "nothing.sock"), t.TempDir(), nil, &strings.Builder{})
	if attached || err != nil {
		t.Errorf("attached = %v, err = %v, want no attach and no error", attached, err)
	}
}

// The screen opens on the project whose folder it was started in, so a person
// standing in one project does not land on another.
func TestTheScreenOpensOnTheFolderItWasStartedIn(t *testing.T) {
	home := t.TempDir()
	t.Setenv("ATRUI_HOME", home)
	dir := t.TempDir()
	reg, err := projects.Open("")
	if err != nil {
		t.Fatalf("open the registry: %v", err)
	}
	if _, err := reg.Add(projects.Project{Path: dir}); err != nil {
		t.Fatalf("register: %v", err)
	}

	name, ok := projectForFolder(dir)
	if !ok {
		t.Fatal("the folder was not recognised as a project")
	}
	if got := (socketSource{project: name}).StartProject(); got != name {
		t.Errorf("StartProject = %q, want %q", got, name)
	}
	if _, ok := projectForFolder(t.TempDir()); ok {
		t.Error("a folder that is not a project was recognised as one")
	}
}

// A piped run is never asked a question, because there is nobody to answer it.
func TestAPipedRunIsNotAskedToRegisterItsFolder(t *testing.T) {
	t.Setenv("ATRUI_HOME", t.TempDir())
	var out strings.Builder
	if name := offerToRegister(context.Background(), screenServer(t), t.TempDir(), strings.NewReader("y\n"), &out); name != "" {
		t.Errorf("a piped run registered %q", name)
	}
	if out.Len() != 0 {
		t.Errorf("a piped run was asked a question: %q", out.String())
	}
}

// A status that cannot be read is reported, not silently drawn as an empty
// screen, because an empty screen looks like "nothing is happening".
func TestAnUnreachableDaemonIsReported(t *testing.T) {
	src := socketSource{sock: filepath.Join(t.TempDir(), "gone.sock")}
	if _, err := src.Snapshot(context.Background()); err == nil {
		t.Fatal("a missing daemon was not reported")
	}
	if _, err := src.Submit(context.Background(), "say hi"); err == nil {
		t.Fatal("a missing daemon was not reported on submit")
	}
}

// A slow daemon is given up on rather than hanging the screen forever.
func TestASlowDaemonDoesNotHangTheScreen(t *testing.T) {
	sock := shortSocketPath(t)
	srv, err := bus.Listen(sock)
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	go srv.Serve(ctx)
	t.Cleanup(func() { srv.Close() })
	srv.Handle(opStatus, func(ctx context.Context, _ bus.Request) (string, error) {
		<-ctx.Done()
		return "", ctx.Err()
	})

	start := time.Now()
	if _, err := (socketSource{sock: sock}).Snapshot(context.Background()); err == nil {
		t.Fatal("a daemon that never answers was not reported")
	}
	if took := time.Since(start); took > attachStatusWait+2*time.Second {
		t.Errorf("the screen waited %v for a status", took)
	}
}

// serveDaemonSockets starts the two sockets the daemon now listens on, wired
// exactly as the fleet wires them: agent commands on one, screen operations on
// the other. It returns both paths.
func serveDaemonSockets(t *testing.T) (agentSock, controlSock string) {
	t.Helper()
	d := newDaemon(nil)
	agentSock = shortSocketPath(t)
	controlSock = filepath.Join(filepath.Dir(agentSock), "control.sock")

	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	for _, pair := range []struct {
		path    string
		connect func(bus.Server)
	}{
		{agentSock, d.register},
		{controlSock, d.registerScreen},
	} {
		srv, err := bus.Listen(pair.path)
		if err != nil {
			t.Fatalf("listen on %s: %v", pair.path, err)
		}
		pair.connect(srv)
		go srv.Serve(ctx)
		t.Cleanup(func() { srv.Close() })
	}
	return agentSock, controlSock
}

// An agent or a test can reach the agent socket, so the owner-only operations
// must not be answered there. The screen socket is the only one that knows
// screen.submit exists.
func TestTheAgentSocketRefusesScreenSubmit(t *testing.T) {
	agentSock, controlSock := serveDaemonSockets(t)
	req := bus.Request{Op: opSubmit, Params: map[string]string{"line": "ship it"}}

	refused, err := bus.Call(context.Background(), agentSock, req)
	if err != nil {
		t.Fatalf("call the agent socket: %v", err)
	}
	if refused.OK {
		t.Fatal("the agent socket answered screen.submit, so an agent could submit work")
	}
	if !strings.Contains(refused.Error, bus.ErrUnknownOp.Error()) {
		t.Fatalf("agent socket said %q, want an unknown-operation refusal", refused.Error)
	}

	// The control socket has the handler. This daemon has no fleet, so the
	// handler reports that: reaching it at all is the point of the check.
	answered, err := bus.Call(context.Background(), controlSock, req)
	if err != nil {
		t.Fatalf("call the control socket: %v", err)
	}
	if strings.Contains(answered.Error, bus.ErrUnknownOp.Error()) {
		t.Fatalf("the control socket refused screen.submit: %q", answered.Error)
	}
}
