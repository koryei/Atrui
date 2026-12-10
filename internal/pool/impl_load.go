package pool

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

// rosterFile mirrors the layout of swarm/seats.yaml.
type rosterFile struct {
	Seats    []rosterEntry  `yaml:"seats"`
	Accounts []accountEntry `yaml:"accounts"`
	// GlobalDailyBudgetUSD optionally caps what all accounts together may
	// spend per day, as a second safety net on top of each account's own cap.
	GlobalDailyBudgetUSD float64 `yaml:"global_daily_budget_usd"`
	// GlobalSleepFraction is the share of the global daily budget (for example
	// 0.95) at which every account goes to sleep until the next UTC day. Zero
	// means no sleep threshold: only the hard cap applies.
	GlobalSleepFraction float64 `yaml:"global_sleep_fraction"`
}

// roster is a validated seats.yaml: command-line seats plus API accounts.
type roster struct {
	Seats    []Seat
	Accounts []Account
	// GlobalDailyUSD is zero when no global daily cap is set.
	GlobalDailyUSD float64
	// GlobalSleepFraction is zero when no sleep threshold is set.
	GlobalSleepFraction float64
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
	file, err := readRoster(path)
	if err != nil {
		return nil, err
	}
	r := newRegistry(file.Seats, time.Now)
	// Without a database file, the spending ledger lives in memory.
	if err := r.attachAccounts(file, nil); err != nil {
		return nil, err
	}
	return r, nil
}

// readRoster loads and validates the roster file.
func readRoster(path string) (roster, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return roster{}, fmt.Errorf("read seat roster: %w", err)
	}
	parsed, err := parseRoster(data)
	if err != nil {
		return roster{}, fmt.Errorf("seat roster %s: %w", path, err)
	}
	return parsed, nil
}

func parseRoster(data []byte) (roster, error) {
	decoder := yaml.NewDecoder(bytes.NewReader(data))
	decoder.KnownFields(true)

	var file rosterFile
	if err := decoder.Decode(&file); err != nil && !errors.Is(err, io.EOF) {
		return roster{}, err
	}
	if len(file.Seats) == 0 && len(file.Accounts) == 0 {
		return roster{}, errors.New("no seats or accounts listed")
	}
	if file.GlobalDailyBudgetUSD < 0 || math.IsNaN(file.GlobalDailyBudgetUSD) || math.IsInf(file.GlobalDailyBudgetUSD, 0) {
		return roster{}, errors.New("global_daily_budget_usd must be zero (off) or a positive amount")
	}

	if f := file.GlobalSleepFraction; f < 0 || f > 1 || math.IsNaN(f) {
		return roster{}, errors.New("global_sleep_fraction must be between 0 (off) and 1, for example 0.95")
	}
	if file.GlobalSleepFraction > 0 && file.GlobalDailyBudgetUSD == 0 {
		return roster{}, errors.New("global_sleep_fraction needs global_daily_budget_usd, because it is a share of it")
	}

	// Seat and account names share one namespace so the dashboard and the
	// logs never show two different things under the same name.
	seen := map[string]bool{}
	out := roster{GlobalDailyUSD: file.GlobalDailyBudgetUSD, GlobalSleepFraction: file.GlobalSleepFraction}
	for i, entry := range file.Seats {
		seat, err := validateEntry(entry)
		if err != nil {
			return roster{}, fmt.Errorf("seat #%d: %w", i+1, err)
		}
		if seen[seat.ID] {
			return roster{}, fmt.Errorf("seat #%d: duplicate id %q", i+1, seat.ID)
		}
		seen[seat.ID] = true
		out.Seats = append(out.Seats, seat)
	}
	for i, entry := range file.Accounts {
		account, err := validateAccount(entry)
		if err != nil {
			return roster{}, fmt.Errorf("account #%d: %w", i+1, err)
		}
		if seen[account.ID] {
			return roster{}, fmt.Errorf("account #%d: duplicate id %q", i+1, account.ID)
		}
		seen[account.ID] = true
		out.Accounts = append(out.Accounts, account)
	}
	return out, nil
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

func validProvider(p Provider) bool {
	return p == ProviderCodex || p == ProviderClaude || p == ProviderVibe
}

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
