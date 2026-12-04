package main

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

// A goal is something a person asked for in their own words ("add a login
// page"). The orchestrator cuts it into small tasks; together they are a
// "thread" in the workspace.
const (
	goalPlanning = "planning"
	goalPlanned  = "planned"
	goalFailed   = "failed"
)

// goalRecord is one goal as remembered on disk.
type goalRecord struct {
	ID      string    `json:"id"`
	Title   string    `json:"title"`
	By      string    `json:"by,omitempty"`
	Created time.Time `json:"created"`
	State   string    `json:"state"`
	Tasks   int       `json:"tasks,omitempty"`
	Error   string    `json:"error,omitempty"`
}

// goalLog keeps the goals of one project in <project>/.atrui/goals.jsonl.
// Every change appends the whole record again; reading takes the newest line
// for each goal. Appending never rewrites earlier lines, so a crash cannot
// damage them.
type goalLog struct {
	path string
	mu   sync.Mutex
}

func newGoalLog(projectDir string) *goalLog {
	return &goalLog{path: filepath.Join(projectDir, stateDirName, "goals.jsonl")}
}

// newGoalID makes an id that is short, unique and safe in a git branch name.
func newGoalID(now time.Time) string {
	return fmt.Sprintf("g%x", now.UnixNano()/1000)
}

func (g *goalLog) append(rec goalRecord) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	if err := os.MkdirAll(filepath.Dir(g.path), 0o755); err != nil {
		return err
	}
	file, err := os.OpenFile(g.path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	defer file.Close()
	line, err := json.Marshal(rec)
	if err != nil {
		return err
	}
	_, err = file.Write(append(line, '\n'))
	return err
}

// list returns every goal, newest first.
func (g *goalLog) list() ([]goalRecord, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	file, err := os.Open(g.path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer file.Close()

	latest := map[string]goalRecord{}
	scanner := bufio.NewScanner(file)
	scanner.Buffer(make([]byte, 0, 64<<10), 1<<20)
	for scanner.Scan() {
		var rec goalRecord
		if json.Unmarshal(scanner.Bytes(), &rec) == nil && rec.ID != "" {
			latest[rec.ID] = rec
		}
	}
	out := make([]goalRecord, 0, len(latest))
	for _, rec := range latest {
		out = append(out, rec)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Created.After(out[j].Created) })
	return out, scanner.Err()
}

// goalTitle shortens what a person typed into a heading.
func goalTitle(text string) string {
	line := strings.Join(strings.Fields(text), " ")
	if r := []rune(line); len(r) > 80 {
		line = string(r[:77]) + "…"
	}
	return line
}
