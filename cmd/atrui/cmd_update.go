package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"time"

	"github.com/koryei/atrui/internal/update"
)

// updateWait is how long the whole update may take. Building from source on a
// slow computer is the slow case, so this is generous.
const updateWait = 10 * time.Minute

// newUpdateChecker finds the newest release. Tests replace it so they never
// reach GitHub.
var newUpdateChecker = func() update.Checker { return update.NewChecker(update.Repo) }

// runningProgram is the file this program is running from. Tests replace it so
// they never touch the real binary.
var runningProgram = programPath

// runUpdate replaces this program with the newest Atrui.
//
// It looks for a published release first. When there is none (or the release
// has no build for this computer) it builds the newest code from the main
// branch instead, so the command works from the first day of the project.
func runUpdate(args []string, stdout, stderr io.Writer) error {
	flags := flag.NewFlagSet("update", flag.ContinueOnError)
	flags.SetOutput(stderr)
	check := flags.Bool("check", false, "only say whether a newer version is available")
	restart := flags.Bool("restart", false, "start the new version when the update is done")
	if err := parseFlags(flags, args); err != nil {
		return err
	}

	target, err := runningProgram()
	if err != nil {
		return err
	}

	ctx, cancel := context.WithTimeout(context.Background(), updateWait)
	defer cancel()

	release, err := newUpdateChecker().Latest(ctx)
	switch {
	case errors.Is(err, update.ErrNoRelease):
		// Nothing has been published yet. Building the newest code is the
		// only way forward, and it is not a failure.
		release = update.Release{}
	case err != nil:
		return err
	}

	if release.Version != "" && !update.Newer(release.Version, update.Version) {
		fmt.Fprintf(stdout, "Atrui is up to date (%s).\n", update.Version)
		return nil
	}
	if *check {
		if release.Version == "" {
			fmt.Fprintln(stdout, "No release has been published yet. `atrui update` builds the newest code from main.")
			return nil
		}
		fmt.Fprintf(stdout, "A newer Atrui is available: %s (you have %s).\nRun `atrui update` to install it.\n",
			release.Version, update.Version)
		return nil
	}

	if release.Version == "" {
		fmt.Fprintln(stdout, "No release has been published yet; building the newest code from main.")
	}
	fmt.Fprintf(stdout, "Updating Atrui at %s…\n", target)
	result, err := update.Install(ctx, release, target)
	if err != nil {
		return err
	}
	forgetUpdate() // the note on the screen is out of date now
	if result.Built {
		fmt.Fprintln(stdout, "Updated to the newest code on main (built from source).")
	} else {
		fmt.Fprintf(stdout, "Updated to %s.\n", result.Version)
	}
	if *restart {
		return restartProgram(target)
	}
	fmt.Fprintln(stdout, "Start Atrui again to use the new version.")
	return nil
}

// programPath is the file this program is running from, with symlinks
// resolved, so an update replaces the real file and not a link pointing at it.
func programPath() (string, error) {
	path, err := os.Executable()
	if err != nil {
		return "", fmt.Errorf("find where atrui is installed: %w", err)
	}
	if real, err := filepath.EvalSymlinks(path); err == nil {
		path = real
	}
	return path, nil
}

// restartProgram starts the new version in place of this one, on the same
// terminal, and waits for it to finish.
func restartProgram(target string) error {
	cmd := exec.Command(target)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	return cmd.Run()
}

// atruiHome is the folder Atrui keeps its own settings in: $ATRUI_HOME when it
// is set, else ~/.atrui. It is never inside a project, so removing it can
// never touch someone's code.
func atruiHome() (string, error) {
	if home := os.Getenv("ATRUI_HOME"); home != "" {
		return home, nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("find your home folder: %w", err)
	}
	return filepath.Join(home, ".atrui"), nil
}

// updateCachePath is where the answer of the last update check is remembered.
func updateCachePath() string {
	home, err := atruiHome()
	if err != nil {
		return ""
	}
	return filepath.Join(home, "update.json")
}
