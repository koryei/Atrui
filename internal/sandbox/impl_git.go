package sandbox

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os/exec"
	"strings"
)

// runGit runs one git command inside dir and returns what it printed on
// standard output, trimmed. A failure carries git's own explanation so the
// error message tells a person what actually went wrong.
//
// Prompts are switched off: an unattended daemon must fail loudly, never wait
// for someone to type a password.
func runGit(ctx context.Context, dir string, args ...string) (string, error) {
	fullArgs := append([]string{"-C", dir, "-c", "core.hooksPath=/dev/null"}, args...)
	cmd := exec.CommandContext(ctx, "git", fullArgs...)
	cmd.Env = scrubbedEnv("GIT_TERMINAL_PROMPT=0")

	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		reason := strings.TrimSpace(stderr.String())
		if reason == "" {
			reason = err.Error()
		}
		return "", fmt.Errorf("git %s: %s", args[0], reason)
	}
	return strings.TrimSpace(stdout.String()), nil
}

// gitSucceeds reports whether a git command exits 0. It is for yes/no
// questions such as "does this branch exist?".
func gitSucceeds(ctx context.Context, dir string, args ...string) bool {
	_, err := runGit(ctx, dir, args...)
	return err == nil && ctx.Err() == nil
}

// errGitMissing is returned when git itself is not installed.
var errGitMissing = errors.New("git is not installed or not on PATH")

func ensureGit() error {
	if _, err := exec.LookPath("git"); err != nil {
		return errGitMissing
	}
	return nil
}
