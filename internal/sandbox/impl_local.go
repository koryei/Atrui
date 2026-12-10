package sandbox

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
)

// provisioner is the part that differs between kinds of environment: how a
// ticket's working folder is made and removed. Everything else (bookkeeping,
// file-scope locks, running commands) is shared by localEnvironment.
type provisioner interface {
	// create prepares the working folder at path for the spec and returns the
	// name of the git branch the work happens on.
	create(ctx context.Context, spec Spec, path string) (branch string, err error)
	// remove deletes the working folder (and branch) of an environment.
	remove(ctx context.Context, env Env) error
}

// localEnvironment keeps each environment as a folder under root and hands the
// folder-making work to a provisioner.
type localEnvironment struct {
	mu    sync.Mutex
	root  string // absolute
	prov  provisioner
	envs  map[string]Env
	locks *lockTable
}

func newLocalEnvironment(root string, prov provisioner) (*localEnvironment, error) {
	abs, err := filepath.Abs(root)
	if err != nil {
		return nil, fmt.Errorf("resolve environment folder: %w", err)
	}
	return &localEnvironment{root: abs, prov: prov, envs: map[string]Env{}, locks: newLockTable()}, nil
}

func (l *localEnvironment) CreateEnv(ctx context.Context, spec Spec) (Env, error) {
	if err := ctx.Err(); err != nil {
		return Env{}, err
	}
	if err := validateSpec(spec); err != nil {
		return Env{}, fmt.Errorf("%w: %v", ErrInvalidSpec, err)
	}

	l.mu.Lock()
	defer l.mu.Unlock()

	if _, exists := l.envs[spec.TicketID]; exists {
		return Env{}, fmt.Errorf("%w: %s", ErrEnvExists, spec.TicketID)
	}
	if conflicts := l.locks.conflicts(spec.FileScope); len(conflicts) > 0 {
		return Env{}, &ScopeError{Conflicts: conflicts}
	}

	dir := filepath.Join(l.root, spec.TicketID)
	branch, err := l.prov.create(ctx, spec, dir)
	if err != nil {
		return Env{}, fmt.Errorf("create environment: %w", err)
	}

	env := Env{
		ID:        spec.TicketID,
		TicketID:  spec.TicketID,
		Path:      dir,
		Branch:    branch,
		FileScope: slices.Clone(spec.FileScope),
		CreatedAt: time.Now(),
	}
	l.envs[env.ID] = env
	l.locks.claim(env.ID, env.FileScope)
	return env, nil
}

func (l *localEnvironment) RunCmd(ctx context.Context, envID, name string, args ...string) (CmdResult, error) {
	env, err := l.lookup(envID)
	if err != nil {
		return CmdResult{}, err
	}

	var stdout, stderr bytes.Buffer
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Dir = env.Path
	cmd.Env = scrubbedEnv()
	cmd.Stdout, cmd.Stderr = &stdout, &stderr

	started := time.Now()
	runErr := cmd.Run()
	result := CmdResult{Stdout: stdout.String(), Stderr: stderr.String(), Duration: time.Since(started)}

	var exitErr *exec.ExitError
	switch {
	case runErr == nil:
	case errors.As(runErr, &exitErr):
		result.ExitCode = exitErr.ExitCode() // the command ran and failed: not a Go error
	default:
		return result, fmt.Errorf("run %s: %w", name, runErr)
	}
	// A command stopped by cancellation or timeout is an error for the caller.
	return result, ctx.Err()
}

func (l *localEnvironment) DestroyEnv(ctx context.Context, envID string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	l.mu.Lock()
	defer l.mu.Unlock()

	env, ok := l.envs[envID]
	if !ok {
		return fmt.Errorf("%w: %q", ErrUnknownEnv, envID)
	}
	if err := l.prov.remove(ctx, env); err != nil {
		return fmt.Errorf("remove environment: %w", err)
	}
	delete(l.envs, envID)
	l.locks.release(envID)
	return nil
}

// DestroyAll removes every live environment. It keeps going after a failure so
// one stuck folder cannot leave the others behind, and reports all failures.
func (l *localEnvironment) DestroyAll(ctx context.Context) error {
	var failures []error
	for _, env := range l.ListEnvs() {
		if err := l.DestroyEnv(ctx, env.ID); err != nil {
			failures = append(failures, err)
		}
	}
	return errors.Join(failures...)
}

func (l *localEnvironment) CheckScope(scope []string) []ScopeConflict {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.locks.conflicts(scope)
}

func (l *localEnvironment) ListEnvs() []Env {
	l.mu.Lock()
	defer l.mu.Unlock()

	out := make([]Env, 0, len(l.envs))
	for _, env := range l.envs {
		out = append(out, env)
	}
	slices.SortFunc(out, func(a, b Env) int { return a.CreatedAt.Compare(b.CreatedAt) })
	return out
}

func (l *localEnvironment) lookup(envID string) (Env, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	env, ok := l.envs[envID]
	if !ok {
		return Env{}, fmt.Errorf("%w: %q", ErrUnknownEnv, envID)
	}
	return env, nil
}

// validateSpec keeps ticket IDs safe to use as folder names and insists on a
// declared file scope.
func validateSpec(spec Spec) error {
	id := spec.TicketID
	switch {
	case id == "" || id == "." || id == "..":
		return errors.New("ticket id is required")
	case strings.ContainsAny(id, `/\`):
		return fmt.Errorf("ticket id %q must not contain path separators", id)
	case len(spec.FileScope) == 0:
		return errors.New("file scope is required")
	}
	return nil
}

// branchFor names the git branch a ticket's work happens on.
func branchFor(ticketID string) string { return "atrui/" + ticketID }
