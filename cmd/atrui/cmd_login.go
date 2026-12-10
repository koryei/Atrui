package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"

	"github.com/koryei/atrui/internal/pool"
)

// runSeatsLogin signs one seat in: `atrui seats login <seat-id>`.
//
// Each seat keeps its login in a private folder (its "home"), so seats never
// share credentials. This command creates that folder if needed and then runs
// the provider's own sign-in program (`codex login`, `claude auth login` or
// `vibe --setup`)
// pointed at it. The sign-in is interactive, so it is connected to your
// terminal; Atrui never sees or stores the credentials itself.
func runSeatsLogin(args []string, stdout, stderr io.Writer) error {
	flags, dir := newFlagSet("seats login", stderr)
	if err := parseFlags(flags, args); err != nil {
		return err
	}
	if flags.NArg() != 1 {
		return usageError{errors.New("usage: atrui seats login [--dir <project>] <seat-id>")}
	}

	roster, err := pool.Load(filepath.Join(*dir, swarmDirName, "seats.yaml"))
	if err != nil {
		return withInitHint(err)
	}
	seat, err := findSeat(roster, flags.Arg(0))
	if err != nil {
		return err
	}

	// 0700: the folder will hold a login token, so only its owner may enter.
	if err := os.MkdirAll(seat.Home, 0o700); err != nil {
		return fmt.Errorf("create the login folder for seat %s: %w", seat.ID, err)
	}
	cmd, err := loginCommand(seat)
	if err != nil {
		return err
	}
	fmt.Fprintf(stdout, "Signing in seat %s (%s). Login folder: %s\n", seat.ID, seat.Provider, seat.Home)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, stdout, stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("sign-in for seat %s did not finish: %w", seat.ID, err)
	}
	fmt.Fprintf(stdout, "Seat %s is signed in.\n", seat.ID)
	return nil
}

// findSeat looks a seat up by ID and, when it is not there, lists the valid
// IDs so a typo is easy to correct.
func findSeat(roster pool.Pool, id string) (pool.Seat, error) {
	var known []string
	for _, s := range roster.ListSeats() {
		if s.ID == id {
			return s, nil
		}
		known = append(known, s.ID)
	}
	return pool.Seat{}, fmt.Errorf("no seat named %q in swarm/seats.yaml (seats: %v)", id, known)
}

// loginCommand prepares (without running) the sign-in command for a seat. The
// seat's home folder is passed through the environment variable each CLI
// reads, which is what keeps this seat's login separate from every other.
func loginCommand(seat pool.Seat) (*exec.Cmd, error) {
	var program, homeVar string
	var args []string
	switch seat.Provider {
	case pool.ProviderCodex:
		program, args, homeVar = "codex", []string{"login"}, "CODEX_HOME"
	case pool.ProviderClaude:
		program, args, homeVar = "claude", []string{"auth", "login"}, "CLAUDE_CONFIG_DIR"
	case pool.ProviderVibe:
		program, args, homeVar = "vibe", []string{"--setup"}, "VIBE_HOME"
	default:
		return nil, fmt.Errorf("seat %s has provider %q, which Atrui cannot sign in", seat.ID, seat.Provider)
	}

	path, err := exec.LookPath(program)
	if err != nil {
		return nil, fmt.Errorf("the %q program is not installed or not on your PATH, so seat %s cannot sign in", program, seat.ID)
	}
	cmd := exec.Command(path, args...)
	cmd.Env = append(os.Environ(), homeVar+"="+seat.Home)
	return cmd, nil
}
