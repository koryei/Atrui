package harness

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"slices"
	"strings"
	"time"

	"github.com/koryei/atrui/internal/sandbox"
)

// maxCapturedOutput caps how much of each output stream is kept. Agents can be
// chatty; the end of the output is what explains a failure, so the tail is kept.
const maxCapturedOutput = 256 * 1024

// invocation is a fully prepared process launch: what to run, which extra
// environment variables to set, and in which folder.
type invocation struct {
	Name string
	Args []string
	Env  []string // extra KEY=VALUE pairs on top of the normal environment
	Dir  string
}

// processResult is the raw outcome of a finished process.
type processResult struct {
	ExitCode int
	Stdout   string
	Stderr   string
	Duration time.Duration
	TimedOut bool
}

// nonInteractiveEnv is given to every agent program. CI=1 tells most tools
// that nobody is at the keyboard, and GIT_TERMINAL_PROMPT=0 makes git fail at
// once instead of asking for a password. A worker must never sit waiting for
// a person to type.
var nonInteractiveEnv = []string{"CI=1", "GIT_TERMINAL_PROMPT=0"}

// agentEnv combines the request's extra settings with the adapter's own. The
// adapter's come last, so a request can never replace a seat's login folder.
func agentEnv(req Request, own ...string) []string {
	return append(slices.Clone(req.Env), own...)
}

// ErrCLINotFound means the agent program is not installed (or not on PATH).
var ErrCLINotFound = errors.New("agent CLI not found")

// runProcess starts the program and waits for it. It returns an error only when
// the process could not be run at all, or when ctx was cancelled (shutdown). A
// program that ran and failed is reported through ExitCode, and one stopped by
// a deadline through TimedOut.
func runProcess(ctx context.Context, inv invocation) (processResult, error) {
	path, err := exec.LookPath(inv.Name)
	if err != nil {
		return processResult{}, fmt.Errorf("%w: %q is not installed or not on PATH", ErrCLINotFound, inv.Name)
	}

	stdout, stderr := &tailBuffer{max: maxCapturedOutput}, &tailBuffer{max: maxCapturedOutput}
	cmd := exec.CommandContext(ctx, path, inv.Args...)
	cmd.Dir = inv.Dir
	// Later entries win: the non-interactive settings override the machine's,
	// and the invocation's (ticket and seat) settings override both.
	cmd.Env = sandbox.ScrubbedEnv(append(slices.Clone(nonInteractiveEnv), inv.Env...)...)
	cmd.Stdout, cmd.Stderr = stdout, stderr
	// Stdin stays empty on purpose: a headless run must never wait for typing.
	cmd.WaitDelay = 3 * time.Second // do not hang on grandchildren that keep the pipes open

	started := time.Now()
	runErr := cmd.Run()
	result := processResult{Stdout: stdout.String(), Stderr: stderr.String(), Duration: time.Since(started)}

	if ctxErr := ctx.Err(); ctxErr != nil {
		if errors.Is(ctxErr, context.DeadlineExceeded) {
			result.TimedOut = true
			result.ExitCode = -1
			return result, nil
		}
		return result, ctxErr // cancelled: the daemon is shutting down
	}

	var exitErr *exec.ExitError
	switch {
	case runErr == nil:
	case errors.As(runErr, &exitErr):
		result.ExitCode = exitErr.ExitCode()
	default:
		return result, fmt.Errorf("run %s: %w", inv.Name, runErr)
	}
	return result, nil
}

// runAgent runs an agent invocation and turns the raw outcome into a Result.
func runAgent(ctx context.Context, inv invocation, label string) (Result, error) {
	p, err := runProcess(ctx, inv)
	if err != nil {
		return Result{}, err
	}

	res := Result{ExitCode: p.ExitCode, Duration: p.Duration, Output: combineOutput(p)}
	switch {
	case p.TimedOut:
		res.Summary = fmt.Sprintf("%s timed out after %s", label, p.Duration.Round(time.Second))
	case p.ExitCode == 0:
		res.Success = true
		res.Summary = fmt.Sprintf("%s finished in %s", label, p.Duration.Round(time.Second))
	default:
		res.RateLimited, res.RetryAfter = detectRateLimit(p.Stdout, p.Stderr)
		res.Summary = failureSummary(label, p)
		if res.RateLimited {
			res.Summary = fmt.Sprintf("%s hit its rate limit (429)", label)
		}
	}
	return res, nil
}

func combineOutput(p processResult) string {
	if strings.TrimSpace(p.Stderr) == "" {
		return p.Stdout
	}
	return p.Stdout + "\n[stderr]\n" + p.Stderr
}

// failureSummary names the exit code and the last line the program printed
// to standard error, which is usually the reason.
func failureSummary(label string, p processResult) string {
	summary := fmt.Sprintf("%s exited with code %d", label, p.ExitCode)
	lines := strings.Split(strings.TrimSpace(p.Stderr), "\n")
	if last := strings.TrimSpace(lines[len(lines)-1]); last != "" {
		if len(last) > 200 {
			last = last[:200] + "..."
		}
		summary += ": " + last
	}
	return summary
}

// requireSeatHome refuses to run when the seat's login folder is missing,
// because the CLI would then silently fall back to whatever login the machine
// has, or fail with a confusing sign-in error.
func requireSeatHome(req Request, loginHint string) error {
	info, err := os.Stat(req.SeatHome)
	if err != nil || !info.IsDir() {
		return fmt.Errorf("%w: seat %s has no login folder at %s (create it by logging in: %s)",
			ErrInvalidRequest, req.SeatID, req.SeatHome, loginHint)
	}
	return nil
}

// tailBuffer is an io.Writer that remembers only the last max bytes written.
type tailBuffer struct {
	max int
	buf []byte
}

func (t *tailBuffer) Write(p []byte) (int, error) {
	t.buf = append(t.buf, p...)
	if len(t.buf) > t.max {
		t.buf = append([]byte(nil), t.buf[len(t.buf)-t.max:]...)
	}
	return len(p), nil
}

func (t *tailBuffer) String() string { return string(t.buf) }
