package main

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"sync"
	"time"
)

// baselineTimeout bounds how long the project's tests may run before a goal.
const baselineTimeout = 15 * time.Minute

// baselineError says why the project's tests do not pass as they stand.
// Message is one plain sentence for the person; Detail is the end of what the
// tests printed, kept for ctrl+d and the log.
type baselineError struct {
	Message string
	Detail  string
}

func (e *baselineError) Error() string { return e.Message }

// baselineMemo remembers the commit whose tests already passed, so a second
// goal on the same code does not run the whole test suite again.
type baselineMemo struct {
	mu     sync.Mutex
	passed string
}

func (m *baselineMemo) seen(commit string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return commit != "" && m.passed == commit
}

func (m *baselineMemo) remember(commit string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.passed = commit
}

// runBaseline runs the project's own test command once, in the project's
// folder, exactly as every planned task will have to pass it later. It returns
// nil when the tests pass.
//
// This is a free check that saves paid work. Every task must pass these tests
// before it is merged, so if they already fail on untouched code, every task
// would be written, paid for, and then thrown away.
func runBaseline(ctx context.Context, dir, command string) *baselineError {
	ctx, cancel := context.WithTimeout(ctx, baselineTimeout)
	defer cancel()

	cmd := exec.CommandContext(ctx, shellName(), shellArgs(command)...)
	cmd.Dir = dir
	cmd.Env = scrubbedEnv("CGO_ENABLED=0")
	cmd.WaitDelay = 3 * time.Second
	out, err := cmd.CombinedOutput()
	if err == nil {
		return nil
	}
	detail := tailOf(string(out), 1500)
	if nothingToTestYet(string(out)) {
		return nil
	}
	if ctx.Err() != nil {
		return &baselineError{
			Message: fmt.Sprintf("The project's tests (%s) took longer than %d minutes, so nothing was started. Reply 2 to use the build check for this goal instead, or give Atrui a faster command: %s", command, int(baselineTimeout.Minutes()), customCheckHint()),
			Detail:  detail,
		}
	}
	var exit *exec.ExitError
	code := -1
	if errors.As(err, &exit) {
		code = exit.ExitCode()
	}
	if code == 126 || code == 127 {
		return &baselineError{
			Message: fmt.Sprintf("The project's tests (%s) could not start here%s. Install what they need in this folder (for example run `pnpm install` or `npm install` once), then send the goal again.", command, lastOutputLine(string(out))),
			Detail:  detail,
		}
	}
	return &baselineError{
		Message: fmt.Sprintf("The project's own tests already fail before any change%s, so no task could pass them and nothing was started. Reply 1 to fix the failing tests first, or 2 to use the build check for this goal.", lastOutputLine(string(out))),
		Detail:  detail,
	}
}

// nothingToTestYet is true when a command failed only because the project has
// no code to check yet (a brand-new Go module says "no packages to vet"). That
// is a project at the start, not a project whose tests are broken.
func nothingToTestYet(output string) bool {
	return strings.Contains(output, "no packages to ")
}

// customCheckHint tells a person how to set their own test command.
func customCheckHint() string {
	return "write it on one line into `" + stateDirName + "/" + testCmdFile + "` in the project folder, then send the goal again. A command that came with the repository is not run until you save it here yourself."
}
