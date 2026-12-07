package main

import (
	"errors"
	"fmt"
	"io"
	"path/filepath"

	"github.com/koryei/atrui/internal/web"
)

// runPasscode is `atrui passcode`: show the six-digit code that guards the
// dashboard from another computer, rotate it, or turn the gate off and on.
//
// The code lives next to the dashboard's other run-time state, so every
// subcommand and the daemon read the same file.
func runPasscode(args []string, stdout, stderr io.Writer) error {
	flags, dir := newFlagSet("passcode", stderr)
	if err := parseFlags(flags, args); err != nil {
		return err
	}
	action := ""
	if rest := flags.Args(); len(rest) > 0 {
		action = rest[0]
	}
	if len(flags.Args()) > 1 {
		return errors.New("usage: atrui passcode [new | off | on]")
	}

	p, err := web.NewPasscode(filepath.Join(*dir, stateDirName))
	if err != nil {
		return err
	}
	switch action {
	case "":
		return printPasscode(stdout, *dir, p)
	case "new":
		if _, err := p.Rotate(); err != nil {
			return err
		}
		fmt.Fprintln(stdout, "A new code. Anyone already signed in stays signed in.")
		return printPasscode(stdout, *dir, p)
	case "off":
		if _, err := p.SetOff(true); err != nil {
			return err
		}
		fmt.Fprintln(stdout, "The passcode gate is off. Anyone who can reach the dashboard is treated as the owner, so only do this on a machine you trust.")
		return nil
	case "on":
		if _, err := p.SetOff(false); err != nil {
			return err
		}
		fmt.Fprintln(stdout, "The passcode gate is on.")
		return printPasscode(stdout, *dir, p)
	}
	return fmt.Errorf("%q is not an action; use new, off or on", action)
}

// printPasscode shows the code and where to type it. When the gate is off it
// says so instead of inventing a code.
func printPasscode(stdout io.Writer, dir string, p *web.Passcode) error {
	if p.Off() {
		fmt.Fprintln(stdout, "The passcode gate is off (atrui passcode on turns it back on).")
		return nil
	}
	address, _ := dashboardAddress(dir, "")
	fmt.Fprintf(stdout, "Passcode: %s\nOpen:     http://%s/\n", p.Code(), address)
	return nil
}
