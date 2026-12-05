package pool

import (
	"fmt"
	"time"
)

// Open reads the seats.yaml roster like Load, and additionally remembers seat
// state in a SQLite database: which seats are busy or resting (and until when),
// plus a rolling five-hour usage history. Restarting the daemon therefore keeps
// cooldown timers and the fairness of seat rotation.
//
// The roster file stays the source of truth for which seats exist; the
// database is brought in line with it on every Open.
func Open(rosterPath string, opts OpenOptions) (Pool, error) {
	return openWithClock(rosterPath, opts, time.Now)
}

// openWithClock is Open with an injectable clock, so tests can move time.
func openWithClock(rosterPath string, opts OpenOptions, now func() time.Time) (*registry, error) {
	if opts.DBPath == "" {
		return nil, fmt.Errorf("open seat pool: a database path is required")
	}
	file, err := readRoster(rosterPath)
	if err != nil {
		return nil, err
	}
	file = withoutSkipped(file, opts.SkipAccount)
	store, err := openStore(opts.DBPath)
	if err != nil {
		return nil, err
	}

	r := newRegistry(file.Seats, now)
	r.store = store
	r.heldRunCostUSD = opts.HeldRunCostUSD
	if err := restoreFromStore(r, file.Seats, opts.ResetBusy); err != nil {
		store.Close()
		return nil, fmt.Errorf("restore seat state: %w", err)
	}
	if err := r.attachAccounts(file, store.db); err != nil {
		store.Close()
		return nil, err
	}
	return r, nil
}

func restoreFromStore(r *registry, roster []Seat, resetBusy bool) error {
	if err := r.store.syncRoster(roster); err != nil {
		return err
	}
	if resetBusy {
		if err := r.store.resetBusy(); err != nil {
			return err
		}
	}
	saved, err := r.store.load(r.now())
	if err != nil {
		return err
	}
	r.restore(saved)
	return nil
}

// withoutSkipped drops the accounts the caller asked to leave out.
func withoutSkipped(file roster, skip func(Account) bool) roster {
	if skip == nil {
		return file
	}
	kept := file.Accounts[:0:0]
	for _, entry := range file.Accounts {
		if !skip(entry) {
			kept = append(kept, entry)
		}
	}
	file.Accounts = kept
	return file
}
