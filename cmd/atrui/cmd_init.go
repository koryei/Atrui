package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/koryei/atrui/swarm"
)

// runInit creates swarm/seats.yaml and swarm/TASKS.jsonl from the built-in
// templates. Files that already exist are left alone, so running it twice can
// never overwrite someone's real roster.
func runInit(args []string, stdout, stderr io.Writer) error {
	flags, dir := newFlagSet("init", stderr)
	if err := parseFlags(flags, args); err != nil {
		return err
	}

	target := filepath.Join(*dir, swarmDirName)
	if err := os.MkdirAll(target, 0o755); err != nil {
		return fmt.Errorf("create %s: %w", target, err)
	}
	// The built-in example tickets are saved under the name the board reads.
	for _, file := range []struct{ template, name string }{
		{"seats.yaml", "seats.yaml"},
		{"TASKS.example.jsonl", "TASKS.jsonl"},
	} {
		name := file.name
		created, err := writeTemplate(target, file.template, name)
		if err != nil {
			return err
		}
		shown := filepath.Join(swarmDirName, name)
		if created {
			fmt.Fprintf(stdout, "created %s\n", shown)
		} else {
			fmt.Fprintf(stdout, "kept existing %s\n", shown)
		}
	}

	added, err := ensureIgnored(*dir, stateDirName+"/")
	if err != nil {
		return err
	}
	if added {
		fmt.Fprintf(stdout, "added %s/ to .gitignore (run-time state, never commit it)\n", stateDirName)
	}

	fmt.Fprintln(stdout, "\nNext steps:")
	fmt.Fprintln(stdout, "  1. Edit swarm/seats.yaml so it lists your real seats.")
	fmt.Fprintln(stdout, "  2. Log in once per seat inside its home folder (see the comments in that file).")
	fmt.Fprintln(stdout, "  3. Run `atrui seats` to check the roster, then `atrui start`.")
	return nil
}

// ensureIgnored makes sure the project's .gitignore lists pattern, so run-time
// state (seat logins, worktrees) can never be committed by accident. It reports
// whether it had to add the line.
func ensureIgnored(dir, pattern string) (added bool, err error) {
	path := filepath.Join(dir, ".gitignore")
	existing, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return false, fmt.Errorf("read .gitignore: %w", err)
	}
	for _, line := range strings.Split(string(existing), "\n") {
		if strings.TrimSpace(line) == pattern || strings.TrimSpace(line) == "/"+pattern {
			return false, nil
		}
	}

	entry := pattern + "\n"
	if len(existing) > 0 && !strings.HasSuffix(string(existing), "\n") {
		entry = "\n" + entry
	}
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_APPEND|os.O_CREATE, 0o644)
	if err != nil {
		return false, fmt.Errorf("open .gitignore: %w", err)
	}
	if _, err := file.WriteString(entry); err != nil {
		file.Close()
		return false, fmt.Errorf("write .gitignore: %w", err)
	}
	return true, file.Close()
}

// writeTemplate copies one embedded template into dir. It reports false,
// without error, when the destination already exists.
func writeTemplate(dir, template, name string) (created bool, err error) {
	data, err := swarm.Templates.ReadFile(template)
	if err != nil {
		return false, fmt.Errorf("read built-in template %s: %w", template, err)
	}
	// O_EXCL makes "only create if missing" a single atomic step.
	file, err := os.OpenFile(filepath.Join(dir, name), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if errors.Is(err, os.ErrExist) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("create %s: %w", name, err)
	}
	if _, err := file.Write(data); err != nil {
		file.Close()
		return false, fmt.Errorf("write %s: %w", name, err)
	}
	return true, file.Close()
}
