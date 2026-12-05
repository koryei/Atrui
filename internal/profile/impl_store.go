package profile

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
)

func (p Profile) brief() string {
	var b strings.Builder
	fmt.Fprintf(&b, "Project: %s\n", p.Name)
	switch {
	case p.About != "":
		// The owner's own words come first and are used as written.
		fmt.Fprintf(&b, "\n%s\n", p.About)
	case p.Purpose != "":
		fmt.Fprintf(&b, "\nWhat it is for: %s\n", p.Purpose)
	}
	if len(p.Stack) > 0 {
		fmt.Fprintf(&b, "\nMade with: %s\n", strings.Join(p.Stack, ", "))
	}
	return strings.TrimRight(b.String(), "\n")
}

func (p Profile) summary() string {
	text := p.Purpose
	if p.About != "" {
		text, _, _ = strings.Cut(p.About, "\n")
	}
	if text == "" {
		return "No description yet. Add a few lines to " + AboutFile + " or a README."
	}
	return clip(text)
}

func storedPath(dir string) string { return filepath.Join(dir, filepath.FromSlash(StoredFile)) }

func load(dir string) (Profile, bool) {
	data, err := os.ReadFile(storedPath(dir))
	if err != nil {
		return Profile{}, false
	}
	var p Profile
	if json.Unmarshal(data, &p) != nil {
		return Profile{}, false
	}
	return p, true
}

// refresh saves the profile when anything but the time it was read changed.
func refresh(dir string) (Profile, bool, error) {
	fresh, err := read(dir)
	if err != nil {
		return Profile{}, false, err
	}
	if old, ok := load(dir); ok {
		old.ReadAt = fresh.ReadAt
		if reflect.DeepEqual(old, fresh) {
			return fresh, false, nil
		}
	}
	data, err := json.MarshalIndent(fresh, "", "  ")
	if err != nil {
		return fresh, false, err
	}
	if err := os.MkdirAll(filepath.Dir(storedPath(dir)), 0o755); err != nil {
		return fresh, false, err
	}
	// Write beside the file and rename, so a reader never sees half a file.
	tmp := storedPath(dir) + ".tmp"
	if err := os.WriteFile(tmp, append(data, '\n'), 0o644); err != nil {
		return fresh, false, err
	}
	return fresh, true, os.Rename(tmp, storedPath(dir))
}
