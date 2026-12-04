package main

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/koryei/atrui/internal/connect"
)

// runHome is what a bare `atrui` does on a terminal. A project with nothing
// connected yet is walked through setup first; after that the workspace opens.
func runHome(stdout, stderr io.Writer) error {
	const dir = "."
	if !connect.Configured(dir) {
		connected, err := newWizard(dir, os.Stdin, stdout).run(context.Background())
		if err != nil {
			return err
		}
		if connected == 0 {
			fmt.Fprintln(stdout, "\nNothing is connected yet. Run `atrui connect` whenever you have a key or a login ready.")
			return nil
		}
		fmt.Fprintln(stdout)
	}
	if err := ensureBoard(dir); err != nil {
		return err
	}
	return runStart(nil, stdout, stderr)
}

// ensureBoard makes sure the project has an empty task list, so a project set
// up by the wizard (which never ran `atrui init`) can start straight away.
func ensureBoard(dir string) error {
	path := filepath.Join(dir, swarmDirName, "TASKS.jsonl")
	if _, err := os.Stat(path); err == nil {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return os.WriteFile(path, nil, 0o644)
}
