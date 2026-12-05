package main

import (
	"context"
	"io"
	"os"
	"os/exec"

	"github.com/koryei/atrui/internal/tui"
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

// UpdateCommand makes the fleet a tui.Updater: the command menu runs
// `atrui update` with the screen stepped aside, so the person sees what it
// says and can answer it.
func (f *fleet) UpdateCommand() *exec.Cmd {
	self, err := os.Executable()
	if err != nil {
		self = "atrui"
	}
	cmd := exec.Command(self, "update")
	cmd.Dir = f.dir
	return cmd
}
