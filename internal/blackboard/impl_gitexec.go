package blackboard

import (
	"bytes"
	"context"
	"fmt"
	"os/exec"
	"strings"

	"github.com/koryei/atrui/internal/sandbox"
)

// git runs one git command inside dir and returns its standard output exactly
// as printed. A failure carries git's own explanation so the error tells a
// person what actually went wrong.
//
// Prompts are switched off: an unattended daemon must fail loudly, never wait
// for someone to type a password.
//
// (The sandbox package has a similar helper. The two packages are deliberately
// independent black boxes, so a few lines are repeated instead of shared.)
func git(ctx context.Context, dir string, args ...string) (string, error) {
	fullArgs := append([]string{"-C", dir, "-c", "core.hooksPath=/dev/null"}, args...)
	cmd := exec.CommandContext(ctx, "git", fullArgs...)
	cmd.Env = sandbox.ScrubbedEnv("GIT_TERMINAL_PROMPT=0")

	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		reason := strings.TrimSpace(stderr.String())
		if reason == "" {
			reason = strings.TrimSpace(stdout.String())
		}
		if reason == "" {
			reason = err.Error()
		}
		return "", fmt.Errorf("git %s: %s", subcommand(args), reason)
	}
	return stdout.String(), nil
}

// gitText is git with the output trimmed, for commands that print one value.
func gitText(ctx context.Context, dir string, args ...string) (string, error) {
	out, err := git(ctx, dir, args...)
	return strings.TrimSpace(out), err
}

// gitAs is git with a commit identity guaranteed, for commands that create
// commits (commit, rebase, revert). If the repository already has an identity
// configured it is used as is; otherwise commits are made as "Atrui".
func gitAs(ctx context.Context, dir string, args ...string) (string, error) {
	if email, _ := gitText(ctx, dir, "config", "user.email"); email == "" {
		args = append([]string{"-c", "user.name=Atrui", "-c", "user.email=atrui@localhost"}, args...)
	}
	return git(ctx, dir, args...)
}

// subcommand names the git command for error messages, skipping "-c k=v" pairs.
func subcommand(args []string) string {
	for i := 0; i < len(args); i++ {
		if args[i] == "-c" {
			i++
			continue
		}
		return args[i]
	}
	return ""
}
