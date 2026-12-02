package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"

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
	for _, name := range []string{"seats.yaml", "TASKS.jsonl"} {
		created, err := writeTemplate(target, name)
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

	fmt.Fprintln(stdout, "\nNext steps:")
	fmt.Fprintln(stdout, "  1. Edit swarm/seats.yaml so it lists your real seats.")
	fmt.Fprintln(stdout, "  2. Log in once per seat inside its home folder (see the comments in that file).")
	fmt.Fprintln(stdout, "  3. Run `atrui seats` to check the roster, then `atrui start`.")
	return nil
}

// writeTemplate copies one embedded template into dir. It reports false,
// without error, when the destination already exists.
func writeTemplate(dir, name string) (created bool, err error) {
	data, err := swarm.Templates.ReadFile(name)
	if err != nil {
		return false, fmt.Errorf("read built-in template %s: %w", name, err)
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
