package pool

import (
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	_ "modernc.org/sqlite" // pure-Go SQLite driver: no CGO, cross-compiles everywhere
)

// sqliteStore keeps seat state on disk so a restart does not forget which
// seats are busy, which are resting after a 429, or how hard each one has
// worked in the last five hours.
//
// It only stores facts. All decisions (who gets the next job, when a cooldown
// ends) are made by the in-memory registry, which writes each change here
// BEFORE applying it, so memory never gets ahead of disk.
type sqliteStore struct {
	db *sql.DB
}

const schema = `
CREATE TABLE IF NOT EXISTS seats (
	id              TEXT PRIMARY KEY,
	position        INTEGER NOT NULL,
	role            TEXT NOT NULL,
	provider        TEXT NOT NULL,
	home            TEXT NOT NULL,
	busy            INTEGER NOT NULL DEFAULT 0,
	cooldown_until  INTEGER NOT NULL DEFAULT 0,
	cooldown_reason TEXT NOT NULL DEFAULT ''
);
CREATE TABLE IF NOT EXISTS usage (
	seat_id TEXT NOT NULL,
	used_at INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS usage_by_seat ON usage (seat_id, used_at);
`

// persistedSeat is what the database remembers about one seat.
type persistedSeat struct {
	busy           bool
	cooldownUntil  time.Time
	cooldownReason string
	uses           []time.Time
}

// openStore opens (creating if needed) the database file at path. Times are
// stored as Unix nanoseconds so they compare correctly as plain numbers.
func openStore(path string) (*sqliteStore, error) {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, fmt.Errorf("create database folder: %w", err)
	}
	// MkdirAll leaves an existing folder's mode alone, and older Atrui versions
	// made .atrui world-readable, so tighten our own folder every time.
	if filepath.Base(dir) == ".atrui" {
		if err := os.Chmod(dir, 0o700); err != nil {
			return nil, fmt.Errorf("make the database folder private: %w", err)
		}
	}
	// WAL lets `atrui seats` read while the daemon writes; busy_timeout makes
	// a briefly locked database wait instead of failing.
	dsn := path + "?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)"
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("open seat database: %w", err)
	}
	db.SetMaxOpenConns(1) // one writer at a time; the registry lock already serialises us
	if _, err := db.Exec(schema); err != nil {
		db.Close()
		return nil, fmt.Errorf("prepare seat database: %w", err)
	}
	// The database records which seats and accounts were used and when; keep it
	// owner-only. The WAL side files appear with the first write, so they may
	// not exist yet.
	for _, f := range []string{path, path + "-wal", path + "-shm"} {
		if _, err := os.Stat(f); err == nil {
			if err := os.Chmod(f, 0o600); err != nil {
				db.Close()
				return nil, fmt.Errorf("make the seat database private: %w", err)
			}
		}
	}
	return &sqliteStore{db: db}, nil
}

func (s *sqliteStore) Close() error { return s.db.Close() }

// syncRoster makes the database match seats.yaml: new seats are added, changed
// seats updated (their busy and cooldown state is kept), and seats removed from
// the file are forgotten along with their usage history.
func (s *sqliteStore) syncRoster(roster []Seat) error {
	return s.inTx(func(tx *sql.Tx) error {
		inRoster := make(map[string]bool, len(roster))
		for position, seat := range roster {
			inRoster[seat.ID] = true
			_, err := tx.Exec(`
				INSERT INTO seats (id, position, role, provider, home) VALUES (?, ?, ?, ?, ?)
				ON CONFLICT(id) DO UPDATE SET
					position = excluded.position, role = excluded.role,
					provider = excluded.provider, home = excluded.home`,
				seat.ID, position, seat.Role, seat.Provider, seat.Home)
			if err != nil {
				return err
			}
		}

		rows, err := tx.Query(`SELECT id FROM seats`)
		if err != nil {
			return err
		}
		var stale []string
		for rows.Next() {
			var id string
			if err := rows.Scan(&id); err != nil {
				rows.Close()
				return err
			}
			if !inRoster[id] {
				stale = append(stale, id)
			}
		}
		if err := errors.Join(rows.Err(), rows.Close()); err != nil {
			return err
		}
		for _, id := range stale {
			if _, err := tx.Exec(`DELETE FROM usage WHERE seat_id = ?`, id); err != nil {
				return err
			}
			if _, err := tx.Exec(`DELETE FROM seats WHERE id = ?`, id); err != nil {
				return err
			}
		}
		return nil
	})
}

// load returns the remembered state of every seat. Only usage inside the
// rolling window is returned.
func (s *sqliteStore) load(now time.Time) (map[string]persistedSeat, error) {
	state := map[string]persistedSeat{}

	rows, err := s.db.Query(`SELECT id, busy, cooldown_until, cooldown_reason FROM seats`)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var (
			id, reason string
			busy       bool
			until      int64
		)
		if err := rows.Scan(&id, &busy, &until, &reason); err != nil {
			rows.Close()
			return nil, err
		}
		p := persistedSeat{busy: busy, cooldownReason: reason}
		if until != 0 {
			p.cooldownUntil = time.Unix(0, until)
		}
		state[id] = p
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		return nil, err
	}

	cutoff := now.Add(-UsageWindow).UnixNano()
	rows, err = s.db.Query(`SELECT seat_id, used_at FROM usage WHERE used_at > ? ORDER BY used_at`, cutoff)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var (
			id string
			at int64
		)
		if err := rows.Scan(&id, &at); err != nil {
			rows.Close()
			return nil, err
		}
		if p, ok := state[id]; ok {
			p.uses = append(p.uses, time.Unix(0, at))
			state[id] = p
		}
	}
	return state, errors.Join(rows.Err(), rows.Close())
}

// resetBusy clears every busy flag. The daemon calls it at start-up: any seat
// still marked busy belonged to a previous run that died.
func (s *sqliteStore) resetBusy() error {
	_, err := s.db.Exec(`UPDATE seats SET busy = 0 WHERE busy <> 0`)
	return err
}

// recordAcquire marks a seat busy and logs one use, in a single transaction.
// Uses older than the window are deleted so the table stays small.
func (s *sqliteStore) recordAcquire(id string, at time.Time) error {
	return s.inTx(func(tx *sql.Tx) error {
		if _, err := tx.Exec(`UPDATE seats SET busy = 1 WHERE id = ?`, id); err != nil {
			return err
		}
		if _, err := tx.Exec(`INSERT INTO usage (seat_id, used_at) VALUES (?, ?)`, id, at.UnixNano()); err != nil {
			return err
		}
		_, err := tx.Exec(`DELETE FROM usage WHERE seat_id = ? AND used_at <= ?`, id, at.Add(-UsageWindow).UnixNano())
		return err
	})
}

func (s *sqliteStore) recordCooldown(id string, until time.Time, reason string) error {
	_, err := s.db.Exec(`UPDATE seats SET cooldown_until = ?, cooldown_reason = ? WHERE id = ?`,
		until.UnixNano(), reason, id)
	return err
}

func (s *sqliteStore) recordRelease(id string) error {
	_, err := s.db.Exec(`UPDATE seats SET busy = 0 WHERE id = ?`, id)
	return err
}

// inTx runs fn in a transaction, committing only if it succeeds.
func (s *sqliteStore) inTx(fn func(*sql.Tx) error) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	if err := fn(tx); err != nil {
		tx.Rollback()
		return err
	}
	return tx.Commit()
}
