package blackboard

import (
	"context"
	"errors"
	"os/exec"
	"runtime"
	"time"

	"github.com/koryei/atrui/internal/sandbox"
)

// acceptanceTimeout bounds how long one ticket's acceptance command may run.
const acceptanceTimeout = 15 * time.Minute

// acceptanceOutputLimit is how much of the command's output is kept for the
// error report. The end matters most: that is where failing tests are listed.
const acceptanceOutputLimit = 16 * 1024

// runAcceptance runs a ticket's acceptance command in dir through the system
// shell, so ordinary one-liners such as "go test ./internal/pool/..." work.
// It returns nil when the command exits 0, and an *AcceptanceError otherwise.
//
// CGO is switched off for the command, matching the project's rule that every
// build and test is pure Go.
func runAcceptance(ctx context.Context, dir, command string) error {
	return runCommand(ctx, dir, command, false)
}

// runCommand runs one command for the merge gate. setup says it is the
// worktree's preparation step, which only changes how a failure is described.
func runCommand(ctx context.Context, dir, command string, setup bool) error {
	ctx, cancel := context.WithTimeout(ctx, acceptanceTimeout)
	defer cancel()

	cmd := shellCommand(ctx, command)
	cmd.Dir = dir
	cmd.Env = sandbox.ScrubbedEnv("CGO_ENABLED=0")
	out := &lastBytes{max: acceptanceOutputLimit}
	cmd.Stdout, cmd.Stderr = out, out
	cmd.WaitDelay = 3 * time.Second

	err := cmd.Run()
	if err == nil {
		return nil
	}
	failure := &AcceptanceError{Cmd: command, ExitCode: -1, Output: out.String(), Setup: setup}
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) && ctx.Err() == nil {
		failure.ExitCode = exitErr.ExitCode()
	}
	return failure
}

func shellCommand(ctx context.Context, command string) *exec.Cmd {
	if runtime.GOOS == "windows" {
		return exec.CommandContext(ctx, "cmd", "/C", command)
	}
	return exec.CommandContext(ctx, "sh", "-c", command)
}

// lastBytes is an io.Writer that keeps only the last max bytes written.
type lastBytes struct {
	max int
	buf []byte
}

func (l *lastBytes) Write(p []byte) (int, error) {
	l.buf = append(l.buf, p...)
	if len(l.buf) > l.max {
		l.buf = append([]byte(nil), l.buf[len(l.buf)-l.max:]...)
	}
	return len(p), nil
}

func (l *lastBytes) String() string { return string(l.buf) }
