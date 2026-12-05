package main

import (
	"fmt"
	"os"
	"path/filepath"
)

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
// An empty path means the home folder could not be found, and the caller skips
// the check rather than guessing a location.
func updateCachePath() string {
	home, err := atruiHome()
	if err != nil {
		return ""
	}
	return filepath.Join(home, "update.json")
}
