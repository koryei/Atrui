package sandbox

import (
	"context"
	"fmt"
	"os"
)

// folderProvisioner makes a plain empty folder per ticket. It needs no git
// repository, which makes it handy for tests and for trying the system out.
type folderProvisioner struct{}

func (folderProvisioner) create(_ context.Context, spec Spec, path string) (string, error) {
	if err := os.MkdirAll(path, 0o755); err != nil {
		return "", fmt.Errorf("create folder: %w", err)
	}
	return branchFor(spec.TicketID), nil
}

func (folderProvisioner) remove(_ context.Context, env Env) error {
	return os.RemoveAll(env.Path)
}

// New returns an Environment that gives each ticket a plain folder under root
// (no git involved). The folder is created on first use. For real isolation
// with branches, use NewWorktree.
func New(root string) Environment {
	env, err := newLocalEnvironment(root, folderProvisioner{})
	if err != nil {
		// Only possible if the current directory cannot be determined.
		panic(err)
	}
	return env
}
