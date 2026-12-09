package main

import (
	"os"
	"path/filepath"
)

const (
	// runLogName is the file Atrui's background messages go to while the
	// full-screen view is showing.
	runLogName = "atrui.log"
	// runLogMaxBytes is how big the log may grow before the next start moves it
	// aside (to atrui.log.1, replacing the one before), so it never fills a disk.
	runLogMaxBytes = 5 << 20
)

// openRunLog opens the project's log file for appending and returns it with
// its path.
//
// Behind the full-screen view the terminal belongs to the screen: a message
// printed there is drawn on top of it and scrolls it, which leaves stale
// copies of the header all over the display. So everything Atrui would say
// in the background (what a run cost, why a task was sent back, which
// connection dropped) is written to this file, which also survives a closed
// terminal or a killed tmux session.
func openRunLog(dir string) (*os.File, string, error) {
	folder := filepath.Join(dir, stateDirName)
	if err := os.MkdirAll(folder, 0o700); err != nil {
		return nil, "", err
	}
	// MkdirAll leaves an existing folder's mode alone, and older Atrui versions
	// made .atrui world-readable, so tighten it every time.
	if err := os.Chmod(folder, 0o700); err != nil {
		return nil, "", err
	}
	path := filepath.Join(folder, runLogName)
	if info, err := os.Stat(path); err == nil && info.Size() > runLogMaxBytes {
		_ = os.Rename(path, path+".1") // best effort: a failed move only means a bigger file
	}
	file, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return nil, "", err
	}
	return file, path, nil
}
