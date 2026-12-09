package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
)

// The terminal screen remembers how a person likes it drawn: which look the
// mark is in and which font the name is set in. The choice lives in Atrui's
// own settings folder, never in a project, so removing it can never touch
// someone's code.
//
// It is a preference, not a setting: a file that cannot be read or written
// costs the person nothing but having to pick again.

// uiPrefs is what is remembered between runs.
type uiPrefs struct {
	Look string `json:"look,omitempty"`
	Font string `json:"font,omitempty"`
}

// uiPrefsPath is where the choice is kept. An empty path means the settings
// folder could not be found, and the screen simply does not remember.
func uiPrefsPath() string {
	home, err := atruiHome()
	if err != nil {
		return ""
	}
	return filepath.Join(home, "ui.json")
}

// Preferences makes the fleet a tui.Preferencer: the look and the font the
// person picked last time, either of which may be empty for "no choice yet".
func (f *fleet) Preferences() (look, font string) { return readUIPrefs() }

// SavePreferences remembers the choice for next time.
func (f *fleet) SavePreferences(look, font string) error { return writeUIPrefs(look, font) }

// readUIPrefs reads the choice from Atrui's settings folder. It is a plain
// function rather than a method because a screen attached to a running daemon
// reads the same file: the choice belongs to the person at this computer, not
// to whichever process happens to be drawing.
func readUIPrefs() (look, font string) {
	path := uiPrefsPath()
	if path == "" {
		return "", ""
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return "", ""
	}
	var prefs uiPrefs
	if err := json.Unmarshal(data, &prefs); err != nil {
		return "", ""
	}
	return prefs.Look, prefs.Font
}

// writeUIPrefs keeps the choice for next time. The file is written to a
// temporary name and then renamed, so a crash halfway through leaves the old
// choice rather than half of a new one.
func writeUIPrefs(look, font string) error {
	path := uiPrefsPath()
	if path == "" {
		return fmt.Errorf("Atrui's settings folder could not be found")
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return fmt.Errorf("make the settings folder: %w", err)
	}
	data, err := json.MarshalIndent(uiPrefs{Look: look, Font: font}, "", "  ")
	if err != nil {
		return fmt.Errorf("write the choice: %w", err)
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, append(data, '\n'), 0o644); err != nil {
		return fmt.Errorf("write the choice: %w", err)
	}
	if err := os.Rename(tmp, path); err != nil {
		os.Remove(tmp)
		return fmt.Errorf("keep the choice: %w", err)
	}
	return nil
}
