package pool

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

// rosterFile mirrors the layout of swarm/seats.yaml.
type rosterFile struct {
	Seats []rosterEntry `yaml:"seats"`
}

type rosterEntry struct {
	ID       string   `yaml:"id"`
	Role     Role     `yaml:"role"`
	Provider Provider `yaml:"provider"`
	Home     string   `yaml:"home"`
}

// Load reads a seats.yaml roster and returns a ready-to-use Pool. Every seat
// starts out ready. Typos in the file (unknown keys, bad roles, duplicate IDs)
// are reported instead of silently ignored.
func Load(path string) (Pool, error) {
	roster, err := readRoster(path)
	if err != nil {
		return nil, err
	}
	return newRegistry(roster, time.Now), nil
}

// readRoster loads and validates the roster file.
func readRoster(path string) ([]Seat, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read seat roster: %w", err)
	}
	roster, err := parseRoster(data)
	if err != nil {
		return nil, fmt.Errorf("seat roster %s: %w", path, err)
	}
	return roster, nil
}

func parseRoster(data []byte) ([]Seat, error) {
	decoder := yaml.NewDecoder(bytes.NewReader(data))
	decoder.KnownFields(true)

	var file rosterFile
	if err := decoder.Decode(&file); err != nil && !errors.Is(err, io.EOF) {
		return nil, err
	}
	if len(file.Seats) == 0 {
		return nil, errors.New("no seats listed")
	}

	seen := make(map[string]bool, len(file.Seats))
	roster := make([]Seat, 0, len(file.Seats))
	for i, entry := range file.Seats {
		seat, err := validateEntry(entry)
		if err != nil {
			return nil, fmt.Errorf("seat #%d: %w", i+1, err)
		}
		if seen[seat.ID] {
			return nil, fmt.Errorf("seat #%d: duplicate id %q", i+1, seat.ID)
		}
		seen[seat.ID] = true
		roster = append(roster, seat)
	}
	return roster, nil
}

func validateEntry(e rosterEntry) (Seat, error) {
	switch {
	case strings.TrimSpace(e.ID) == "":
		return Seat{}, errors.New("missing id")
	case !validRole(e.Role):
		return Seat{}, fmt.Errorf("%q has unknown role %q", e.ID, e.Role)
	case !validProvider(e.Provider):
		return Seat{}, fmt.Errorf("%q has unknown provider %q", e.ID, e.Provider)
	case strings.TrimSpace(e.Home) == "":
		return Seat{}, fmt.Errorf("%q is missing home", e.ID)
	}
	return Seat{ID: e.ID, Role: e.Role, Provider: e.Provider, Home: expandHome(e.Home)}, nil
}

func validRole(r Role) bool {
	switch r {
	case RoleOrchestrator, RoleDev, RoleDesign, RoleQA, RoleReserve:
		return true
	}
	return false
}

func validProvider(p Provider) bool { return p == ProviderCodex || p == ProviderClaude }

// expandHome turns a leading "~" into the user's home folder, because YAML
// files are not expanded by the shell.
func expandHome(p string) string {
	if p != "~" && !strings.HasPrefix(p, "~/") {
		return p
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return p
	}
	return filepath.Join(home, strings.TrimPrefix(p, "~"))
}
