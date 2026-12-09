package main

import (
	"bufio"
	"bytes"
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
// A goal that is being worked on in waves is always in one of these phases.
const (
	// phaseBuilding: tasks of the current wave are waiting or running.
	phaseBuilding = "building"
	// phaseAuditing: the wave is done and the goal is being compared with what exists.
	phaseAuditing = "auditing"
	// phaseQA: the audit found nothing missing; the final quality check runs.
	phaseQA = "qa"
	// phasePaused: the next step needs a provider that is resting or out of
	// budget for today. The goal carries on by itself when one is free again.
	phasePaused = "paused"
	// phaseStalled: the goal cannot go on without a person (the same gaps keep
	// coming back, a wave built nothing, or the wave limit was reached).
	phaseStalled = "stalled"
	// phaseCancelled: a person stopped the goal. Its unfinished tasks are off
	// the queue and the wave loop leaves it alone; work already committed
	// stays, because a cancel is not a rollback.
	phaseCancelled = "cancelled"
	// phaseVerified: the goal passed its final quality check.
	phaseVerified = "verified"
)

// maxGoalText is the most of a goal's own words that is kept in its record.
const maxGoalText = 8 << 10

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
	// Tier is the lowest model tier the person asked for in this goal
	// ("tier:astra"). Empty leaves the choice to the routing rule.
	Tier string `json:"tier,omitempty"`
	// Checks lists what only a person can check for this goal (a real outside
	// service, a real device). They are never given to an agent.
	Checks []string `json:"checks,omitempty"`

	// Text is what the person typed, in full (cut at maxGoalText), so a later
	// wave can be audited against it and a restart can plan it again.
	Text string `json:"text,omitempty"`
	// Wave is the round the goal is in: 1 is the first plan, and each audit
	// that finds gaps starts another. Phase says what the goal is doing now (see
	// the phase constants) and PhaseNote why, when that needs saying (a pause or
	// a stop). Both are empty for goals saved before waves existed, which finish
	// the old way: when their last task merges.
	Wave      int    `json:"wave,omitempty"`
	Phase     string `json:"phase,omitempty"`
	PhaseNote string `json:"phase_note,omitempty"`
	// LastWave is a fingerprint of the tasks the latest wave asked for, so a goal
	// that keeps asking for the same thing is noticed. Unclear counts answers of
	// the reviewer that could not be read.
	LastWave string `json:"last_wave,omitempty"`
	Unclear  int    `json:"unclear,omitempty"`
	// FixWaves counts the rounds started only to clear compiler or test warnings,
	// which are allowed a limited number of tries.
	FixWaves int `json:"fix_waves,omitempty"`

	// Completed is when the goal passed the final quality check. For goals
	// saved before waves existed it is when their last task merged.
	Completed time.Time `json:"completed,omitzero"`
	// Preview is a link to try the finished work; PreviewError says why there
	// is none when the preview command failed.
	Preview      string `json:"preview,omitempty"`
	PreviewError string `json:"preview_error,omitempty"`
	// RolledBack is when (and RolledBackBy by whom) the goal was undone.
	RolledBack   time.Time `json:"rolled_back,omitzero"`
	RolledBackBy string    `json:"rolled_back_by,omitempty"`
	// Shipped is when the goal was sent to main, ShippedBy by whom, and ShipURL
	// the pull request that carries it.
	Shipped   time.Time `json:"shipped,omitzero"`
	ShippedBy string    `json:"shipped_by,omitempty"`
	ShipURL   string    `json:"ship_url,omitempty"`
}

// goalLog keeps the goals of one project in <project>/.atrui/goals.jsonl.
// Every change appends the whole record again; reading takes the newest line
// for each goal. Appending never rewrites earlier lines, so a crash cannot
// damage them.
type goalLog struct {
	path string
	mu   sync.Mutex
	// updateMu makes "read a goal, change it, save it" one step.
	updateMu sync.Mutex
}

// goalLogs holds one goalLog per file, so every part of the program that looks
// at a project's goals shares the same locks.
var goalLogs sync.Map

func newGoalLog(projectDir string) *goalLog {
	path := filepath.Join(projectDir, stateDirName, "goals.jsonl")
	if abs, err := filepath.Abs(path); err == nil {
		path = abs
	}
	shared, _ := goalLogs.LoadOrStore(path, &goalLog{path: path})
	return shared.(*goalLog)
}

// newGoalID makes an id that is short, unique and safe in a git branch name.
func newGoalID(now time.Time) string {
	return fmt.Sprintf("g%x", now.UnixNano()/1000)
}

func (g *goalLog) append(rec goalRecord) error {
	g.updateMu.Lock()
	defer g.updateMu.Unlock()
	g.mu.Lock()
	defer g.mu.Unlock()
	if err := os.MkdirAll(filepath.Dir(g.path), 0o755); err != nil {
		return err
	}
	file, err := os.OpenFile(g.path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	line, err := json.Marshal(rec)
	if err != nil {
		file.Close()
		return err
	}
	_, writeErr := file.Write(append(line, '\n'))
	var syncErr error
	if writeErr == nil {
		syncErr = file.Sync()
	}
	closeErr := file.Close()
	return errors.Join(writeErr, syncErr, closeErr)
}

// list returns every goal, newest first.
func (g *goalLog) list() ([]goalRecord, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.listLocked()
}

func (g *goalLog) listLocked() ([]goalRecord, error) {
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

// find returns one goal by its id.
func (g *goalLog) find(id string) (goalRecord, bool) {
	goals, err := g.list()
	if err != nil {
		return goalRecord{}, false
	}
	for _, rec := range goals {
		if rec.ID == id {
			return rec, true
		}
	}
	return goalRecord{}, false
}

// update changes the newest record of a goal and compacts goals.jsonl
// atomically. Several workers can finish tasks at once, so the read, change
// and write happen as one step.
func (g *goalLog) update(id string, change func(*goalRecord)) (goalRecord, error) {
	g.updateMu.Lock()
	defer g.updateMu.Unlock()
	g.mu.Lock()
	defer g.mu.Unlock()

	goals, err := g.listLocked()
	if err != nil {
		return goalRecord{}, err
	}
	idx := -1
	for i := range goals {
		if goals[i].ID == id {
			idx = i
			break
		}
	}
	if idx < 0 {
		return goalRecord{}, errGoalUnknown
	}
	change(&goals[idx])
	if err := g.writeLocked(goals); err != nil {
		return goalRecord{}, err
	}
	return goals[idx], nil
}

func (g *goalLog) writeLocked(goals []goalRecord) error {
	if err := os.MkdirAll(filepath.Dir(g.path), 0o755); err != nil {
		return err
	}
	var buf bytes.Buffer
	for _, rec := range goals {
		line, err := json.Marshal(rec)
		if err != nil {
			return err
		}
		buf.Write(line)
		buf.WriteByte('\n')
	}
	tmp, err := os.CreateTemp(filepath.Dir(g.path), ".goals-*.tmp")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	_, writeErr := tmp.Write(buf.Bytes())
	var syncErr error
	if writeErr == nil {
		syncErr = tmp.Sync()
	}
	closeErr := tmp.Close()
	if err := errors.Join(writeErr, syncErr, closeErr); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), g.path)
}

var errGoalUnknown = errors.New("no such goal")

// goalTitle shortens what a person typed into a heading.
func goalTitle(text string) string {
	line := strings.Join(strings.Fields(text), " ")
	if r := []rune(line); len(r) > 80 {
		line = string(r[:77]) + "…"
	}
	return line
}
