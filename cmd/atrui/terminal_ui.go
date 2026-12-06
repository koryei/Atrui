package main

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/koryei/atrui/internal/tui"
)

// maxPickerFiles is how many files the @ picker is given. A repository with
// more than this is listed up to here, which is still enough to find any file
// by typing a few letters of its path.
const maxPickerFiles = 2000

// The fleet is everything the terminal screen needs: the status and the
// commands, the connect program, the project's files, and the change behind a
// commit.
var (
	_ tui.Source      = (*fleet)(nil)
	_ tui.Connector   = (*fleet)(nil)
	_ tui.FileLister  = (*fleet)(nil)
	_ tui.Differ      = (*fleet)(nil)
	_ tui.Preferencer = (*fleet)(nil)
)

// runTerminalUI shows the full-screen view on the terminal until the person
// quits (which stops the daemon too).
func runTerminalUI(ctx context.Context, f *fleet, _ io.Writer) error {
	return tui.Run(ctx, f, nil, nil)
}

// ConnectCommand makes the fleet a tui.Connector: the Providers view runs
// `atrui connect` with the screen stepped aside.
func (f *fleet) ConnectCommand() *exec.Cmd {
	self, err := os.Executable()
	if err != nil {
		self = "atrui"
	}
	cmd := exec.Command(self, "connect")
	cmd.Dir = f.dir
	return cmd
}

// UpdateCommand makes the fleet a tui.Updater: /update runs `atrui update`
// with the screen stepped aside, so the person sees what it is doing.
func (f *fleet) UpdateCommand() *exec.Cmd {
	self, err := os.Executable()
	if err != nil {
		self = "atrui"
	}
	cmd := exec.Command(self, "update")
	cmd.Dir = f.dir
	return cmd
}

// Files makes the fleet a tui.FileLister: the @ picker offers the project's
// files, so a goal can point at one without typing its whole path. Diff, in
// fleet_workspace.go, already makes it a tui.Differ.
func (f *fleet) Files(ctx context.Context) ([]string, error) {
	return projectFiles(ctx, f.root())
}

// root is the folder the @ picker lists: the first project's, or the folder
// the daemon was started in when no project is running.
func (f *fleet) root() string {
	if len(f.runs) > 0 && f.runs[0].dir != "" {
		return f.runs[0].dir
	}
	if f.dir == "" {
		return "."
	}
	return f.dir
}

// skipDirs are the folders a goal never points at: dependencies, build output
// and the daemon's own state.
var skipDirs = map[string]bool{
	".git": true, ".atrui": true, "node_modules": true, "vendor": true,
	"dist": true, "build": true, "target": true, "__pycache__": true,
	".next": true, ".venv": true, "venv": true,
}

// skipFile says whether a file is one a goal never points at: the operating
// system's clutter, and the environment files that hold keys.
func skipFile(name string) bool {
	return name == ".DS_Store" || name == ".env" || strings.HasPrefix(name, ".env.")
}

// projectFiles lists the files under root, relative to it and with forward
// slashes. An unreadable folder is skipped rather than failing the whole list,
// because a picker that offers most of the project is still useful.
func projectFiles(ctx context.Context, root string) ([]string, error) {
	var files []string
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if d.IsDir() {
			if path != root && skipDirs[d.Name()] {
				return fs.SkipDir
			}
			return nil
		}
		if !d.Type().IsRegular() || skipFile(d.Name()) {
			return nil
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return nil
		}
		files = append(files, filepath.ToSlash(rel))
		if len(files) == maxPickerFiles {
			return fs.SkipAll
		}
		return nil
	})
	if err != nil && !errors.Is(err, fs.SkipAll) {
		return files, err
	}
	return files, nil
}
