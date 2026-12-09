package bus

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	_ "modernc.org/sqlite" // pure Go SQLite, no C compiler needed
)

const (
	defaultQueryLimit = 100
	maxQueryLimit     = 10000
	maxMessageBytes   = 4000
)

// memoryPath asks for a log that lives only in memory (used by tests and by
// programs that do not want a file).
const memoryPath = ":memory:"

// subscriber is one listener on the bus.
type subscriber struct {
	ch    chan Event
	types map[string]bool // empty = every type
}

type eventBus struct {
	db *sql.DB

	mu     sync.Mutex // guards subs and closed
	subs   map[*subscriber]struct{}
	closed bool
}

// Open starts a bus whose events are logged in the SQLite file at path (its
// folder is created if needed). Pass ":memory:" for a log that is not kept.
func Open(path string) (Bus, error) {
	dsn := path
	if path == memoryPath {
		// One connection only: every new connection to ":memory:" would be a
		// separate, empty database.
		dsn = memoryPath
	} else {
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			return nil, fmt.Errorf("create the folder for the event log: %w", err)
		}
		dsn = path + "?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)&_pragma=synchronous(NORMAL)"
	}
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("open the event log: %w", err)
	}
	if path == memoryPath {
		db.SetMaxOpenConns(1)
	}
	if err := createSchema(db); err != nil {
		db.Close()
		return nil, err
	}
	if path != memoryPath {
		// The log holds what every project is doing; keep it owner-only. The
		// side files appear with the first write, so they may not exist yet.
		for _, f := range []string{path, path + "-wal", path + "-shm"} {
			if _, err := os.Stat(f); err == nil {
				_ = os.Chmod(f, 0o600)
			}
		}
	}
	return &eventBus{db: db, subs: map[*subscriber]struct{}{}}, nil
}

func createSchema(db *sql.DB) error {
	_, err := db.Exec(`
CREATE TABLE IF NOT EXISTS events (
	id      INTEGER PRIMARY KEY AUTOINCREMENT,
	at_ns   INTEGER NOT NULL,
	type    TEXT    NOT NULL,
	project TEXT    NOT NULL DEFAULT '',
	ticket  TEXT    NOT NULL DEFAULT '',
	message TEXT    NOT NULL DEFAULT '',
	data    TEXT    NOT NULL DEFAULT ''
);
CREATE INDEX IF NOT EXISTS events_type_at ON events(type, at_ns);
CREATE INDEX IF NOT EXISTS events_project_at ON events(project, at_ns);`)
	if err != nil {
		return fmt.Errorf("prepare the event log: %w", err)
	}
	return nil
}

func (b *eventBus) Publish(ev Event) (Event, error) {
	ev.Type = strings.TrimSpace(ev.Type)
	if ev.Type == "" {
		return Event{}, errors.New("an event needs a type")
	}
	if ev.At.IsZero() {
		ev.At = time.Now()
	}
	ev.At = ev.At.UTC()
	ev.Message = truncate(ev.Message, maxMessageBytes)

	data := ""
	if len(ev.Data) > 0 {
		raw, err := json.Marshal(ev.Data)
		if err != nil {
			return Event{}, fmt.Errorf("event data cannot be stored: %w", err)
		}
		data = string(raw)
	}

	b.mu.Lock()
	if b.closed {
		b.mu.Unlock()
		return Event{}, errors.New("the event bus is closed")
	}
	b.mu.Unlock()

	res, err := b.db.Exec(`INSERT INTO events (at_ns, type, project, ticket, message, data) VALUES (?,?,?,?,?,?)`,
		ev.At.UnixNano(), ev.Type, ev.Project, ev.Ticket, ev.Message, data)
	if err != nil {
		return Event{}, fmt.Errorf("store the event: %w", err)
	}
	ev.ID, _ = res.LastInsertId()

	b.fanOut(ev)
	return ev, nil
}

// fanOut hands the event to every matching subscriber without ever waiting.
func (b *eventBus) fanOut(ev Event) {
	b.mu.Lock()
	defer b.mu.Unlock()
	for s := range b.subs {
		if len(s.types) > 0 && !s.types[ev.Type] {
			continue
		}
		select {
		case s.ch <- ev:
		default: // this listener is behind: drop its copy, never block the sender
		}
	}
}

func (b *eventBus) Subscribe(buffer int, types ...string) (<-chan Event, func()) {
	if buffer < 1 {
		buffer = 1
	}
	s := &subscriber{ch: make(chan Event, buffer), types: map[string]bool{}}
	for _, t := range types {
		s.types[t] = true
	}

	b.mu.Lock()
	if b.closed {
		close(s.ch)
		b.mu.Unlock()
		return s.ch, func() {}
	}
	b.subs[s] = struct{}{}
	b.mu.Unlock()

	var once sync.Once
	return s.ch, func() {
		once.Do(func() {
			b.mu.Lock()
			defer b.mu.Unlock()
			if _, ok := b.subs[s]; ok {
				delete(b.subs, s)
				close(s.ch)
			}
		})
	}
}

func (b *eventBus) Query(f Filter) ([]Event, error) {
	limit := f.Limit
	if limit <= 0 {
		limit = defaultQueryLimit
	}
	limit = min(limit, maxQueryLimit)

	var where []string
	var args []any
	if len(f.Types) > 0 {
		where = append(where, "type IN ("+strings.TrimSuffix(strings.Repeat("?,", len(f.Types)), ",")+")")
		for _, t := range f.Types {
			args = append(args, t)
		}
	}
	if f.Project != "" {
		where = append(where, "project = ?")
		args = append(args, f.Project)
	}
	if !f.Since.IsZero() {
		where = append(where, "at_ns >= ?")
		args = append(args, f.Since.UnixNano())
	}
	query := `SELECT id, at_ns, type, project, ticket, message, data FROM events`
	if len(where) > 0 {
		query += " WHERE " + strings.Join(where, " AND ")
	}
	query += " ORDER BY id DESC LIMIT ?"
	args = append(args, limit)

	rows, err := b.db.Query(query, args...)
	if err != nil {
		return nil, fmt.Errorf("read the event log: %w", err)
	}
	defer rows.Close()

	var out []Event
	for rows.Next() {
		var ev Event
		var atNS int64
		var data string
		if err := rows.Scan(&ev.ID, &atNS, &ev.Type, &ev.Project, &ev.Ticket, &ev.Message, &data); err != nil {
			return nil, err
		}
		ev.At = time.Unix(0, atNS).UTC()
		if data != "" {
			// A damaged data column should not hide the event itself.
			_ = json.Unmarshal([]byte(data), &ev.Data)
		}
		out = append(out, ev)
	}
	return out, rows.Err()
}

func (b *eventBus) Close() error {
	b.mu.Lock()
	if b.closed {
		b.mu.Unlock()
		return nil
	}
	b.closed = true
	for s := range b.subs {
		close(s.ch)
	}
	b.subs = map[*subscriber]struct{}{}
	b.mu.Unlock()
	return b.db.Close()
}

// truncate cuts text to at most max bytes without splitting a character. The
// ellipsis is inside the limit, not on top of it.
func truncate(text string, max int) string {
	if len(text) <= max {
		return text
	}
	const dots = "..."
	room := max - len(dots)
	if room <= 0 {
		// Too short for an ellipsis: a whole-character cut is all that fits.
		cut := text[:max]
		for len(cut) > 0 && !utf8.ValidString(cut) {
			cut = cut[:len(cut)-1]
		}
		return cut
	}
	cut := text[:room]
	for len(cut) > 0 && !utf8.ValidString(cut) {
		cut = cut[:len(cut)-1]
	}
	return cut + dots
}
