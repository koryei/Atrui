package blackboard

import (
	"bytes"
	"context"
	"fmt"
	"os"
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
	return gitEnv(ctx, dir, nil, args...)
}

func gitEnv(ctx context.Context, dir string, extraEnv []string, args ...string) (string, error) {
	fullArgs := append([]string{"-C", dir, "-c", "core.hooksPath=/dev/null"}, args...)
	cmd := exec.CommandContext(ctx, "git", fullArgs...)
	envExtra := make([]string, 0, 1+len(extraEnv))
	envExtra = append(envExtra, "GIT_TERMINAL_PROMPT=0")
	envExtra = append(envExtra, extraEnv...)
	cmd.Env = sandbox.ScrubbedEnv(envExtra...)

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
// commits (commit, rebase, revert).
func gitAs(ctx context.Context, dir string, args ...string) (string, error) {
	return gitAsAuthor(ctx, dir, "", "", args...)
}

// gitAsAuthor runs git with GIT_AUTHOR_NAME / GIT_AUTHOR_EMAIL (and matching
// committer identity) guaranteed. Priority: explicit request fields, process
// GIT_AUTHOR_* env, repo git config user.*, then fallback "Atrui <atrui@localhost>".
func gitAsAuthor(ctx context.Context, dir, authorName, authorEmail string, args ...string) (string, error) {
	reqName := strings.TrimSpace(authorName)
	reqEmail := strings.TrimSpace(authorEmail)

	name := reqName
	if name == "" {
		name = strings.TrimSpace(os.Getenv("GIT_AUTHOR_NAME"))
	}
	if name == "" {
		name, _ = gitText(ctx, dir, "config", "user.name")
	}
	if name == "" {
		name = "Atrui"
	}

	email := reqEmail
	if email == "" {
		email = strings.TrimSpace(os.Getenv("GIT_AUTHOR_EMAIL"))
	}
	if email == "" {
		email, _ = gitText(ctx, dir, "config", "user.email")
	}
	if email == "" {
		email = "atrui@localhost"
	}

	committerName := strings.TrimSpace(os.Getenv("GIT_COMMITTER_NAME"))
	if reqName != "" || committerName == "" {
		committerName = name
	}
	committerEmail := strings.TrimSpace(os.Getenv("GIT_COMMITTER_EMAIL"))
	if reqEmail != "" || committerEmail == "" {
		committerEmail = email
	}

	extra := []string{
		"GIT_AUTHOR_NAME=" + name,
		"GIT_AUTHOR_EMAIL=" + email,
		"GIT_COMMITTER_NAME=" + committerName,
		"GIT_COMMITTER_EMAIL=" + committerEmail,
	}
	return gitEnv(ctx, dir, extra, args...)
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
