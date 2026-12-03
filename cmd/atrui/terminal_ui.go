package main

import (
	"context"
	"io"

	"github.com/koryei/atrui/internal/tui"
)

// runTerminalUI shows the full-screen view on the terminal until the person
// quits (which stops the daemon too).
func runTerminalUI(ctx context.Context, f *fleet, _ io.Writer) error {
	return tui.Run(ctx, f, nil, nil)
}
