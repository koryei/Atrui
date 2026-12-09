package kpi

import (
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"

	_ "modernc.org/sqlite" // pure Go SQLite, no C compiler needed
)

const maxTimelineSizeCache = 256

type timeline struct {
	db *sql.DB
	// sizes remembers how many moments each goal has, so the limit is checked
	// without a query for every file edit.
	mu    sync.Mutex
	sizes map[string]int
}

func openTimeline(path string) (Timeline, error) {
	dsn := path
	if path != ":memory:" {
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			return nil, fmt.Errorf("create the folder for the replay timeline: %w", err)
		}
		dsn = path + "?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)&_pragma=synchronous(NORMAL)"
	}
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("open the replay timeline: %w", err)
	}
	db.SetMaxOpenConns(1) // one writer at a time avoids SQLITE_BUSY across pooled connections
	_, err = db.Exec(`
CREATE TABLE IF NOT EXISTS keyframes (
	id      INTEGER PRIMARY KEY AUTOINCREMENT,
	goal    TEXT    NOT NULL,
	at_ns   INTEGER NOT NULL,
	kind    TEXT    NOT NULL,
	project TEXT    NOT NULL DEFAULT '',
	ticket  TEXT    NOT NULL DEFAULT '',
	agent   TEXT    NOT NULL DEFAULT '',
	role    TEXT    NOT NULL DEFAULT '',
	model   TEXT    NOT NULL DEFAULT '',
	src     TEXT    NOT NULL DEFAULT '',
	dst     TEXT    NOT NULL DEFAULT '',
	text    TEXT    NOT NULL DEFAULT '',
	path    TEXT    NOT NULL DEFAULT '',
	added   INTEGER NOT NULL DEFAULT 0,
	removed INTEGER NOT NULL DEFAULT 0,
	count   INTEGER NOT NULL DEFAULT 0,
	ok      INTEGER NOT NULL DEFAULT 0,
	tail    TEXT    NOT NULL DEFAULT ''
);
CREATE INDEX IF NOT EXISTS keyframes_goal ON keyframes(goal, id);`)
	if err != nil {
		db.Close()
		return nil, fmt.Errorf("prepare the replay timeline: %w", err)
	}
	return &timeline{db: db, sizes: map[string]int{}}, nil
}

func (t *timeline) Record(goal string, k Keyframe) error {
	if goal == "" || k.Kind == "" {
		return errors.New("a keyframe needs a goal and a kind")
	}
	if k.At.IsZero() {
		k.At = time.Now()
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	size, known := t.sizes[goal]
	if !known {
		if err := t.db.QueryRow(`SELECT COUNT(*) FROM keyframes WHERE goal = ?`, goal).Scan(&size); err != nil {
			return err
		}
	}
	if size >= MaxFramesPerGoal && !isMilestone(k.Kind) {
		t.setSize(goal, size)
		return nil // a very long build keeps its milestones only
	}
	_, err := t.db.Exec(`INSERT INTO keyframes
		(goal, at_ns, kind, project, ticket, agent, role, model, src, dst, text, path, added, removed, count, ok, tail)
		VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		goal, k.At.UnixNano(), k.Kind, k.Project, k.Ticket, k.Agent, k.Role, k.Model, k.From, k.To,
		k.Text, k.Path, k.Added, k.Removed, k.Count, k.OK, k.Tail)
	if err == nil {
		if k.Kind == FrameCompleted {
			delete(t.sizes, goal)
		} else {
			t.setSize(goal, size+1)
		}
	}
	return err
}

func (t *timeline) setSize(goal string, n int) {
	if _, exists := t.sizes[goal]; !exists && len(t.sizes) >= maxTimelineSizeCache {
		for k := range t.sizes {
			delete(t.sizes, k)
			break
		}
	}
	t.sizes[goal] = n
}

func (t *timeline) Frames(goal string) ([]Keyframe, error) {
	rows, err := t.db.Query(`SELECT at_ns, kind, project, ticket, agent, role, model, src, dst, text, path, added, removed, count, ok, tail
		FROM keyframes WHERE goal = ? ORDER BY at_ns, id`, goal)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Keyframe
	for rows.Next() {
		var k Keyframe
		var ns int64
		if err := rows.Scan(&ns, &k.Kind, &k.Project, &k.Ticket, &k.Agent, &k.Role, &k.Model, &k.From, &k.To,
			&k.Text, &k.Path, &k.Added, &k.Removed, &k.Count, &k.OK, &k.Tail); err != nil {
			return nil, err
		}
		k.At = time.Unix(0, ns)
		out = append(out, k)
	}
	return out, rows.Err()
}

func (t *timeline) Counts() (map[string]int, error) {
	rows, err := t.db.Query(`SELECT goal, COUNT(*) FROM keyframes GROUP BY goal`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]int{}
	for rows.Next() {
		var goal string
		var n int
		if err := rows.Scan(&goal, &n); err != nil {
			return nil, err
		}
		out[goal] = n
	}
	return out, rows.Err()
}

func (t *timeline) Close() error { return t.db.Close() }
