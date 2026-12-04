package pool

import (
	"os"
	"path/filepath"
	"testing"
)

// An account the caller asks to skip (for example one whose key is still a
// placeholder) must not be listed or handed out, while the others keep working.
func TestSkippedAccountsAreNeitherListedNorRoutedTo(t *testing.T) {
	dir := t.TempDir()
	rosterPath := filepath.Join(dir, "seats.yaml")
	if err := os.WriteFile(rosterPath, []byte(accountsRoster), 0o644); err != nil {
		t.Fatal(err)
	}
	opts := OpenOptions{
		DBPath:      filepath.Join(dir, "state", "pool.db"),
		SkipAccount: func(a Account) bool { return a.ID == "vibe_1" },
	}

	p, err := Open(rosterPath, opts)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()

	for _, a := range p.ListAccounts() {
		if a.ID == "vibe_1" {
			t.Fatal("vibe_1 is still listed although it was skipped")
		}
	}
	if len(p.ListAccounts()) == 0 {
		t.Fatal("every account was skipped; only vibe_1 should have been")
	}
	lease := mustAcquire(t, p, route("T-1", RoleDev, 0))
	if lease.Account.ID == "vibe_1" {
		t.Error("a ticket was routed to the skipped account")
	}
}
