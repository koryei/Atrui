package harness

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"runtime"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/koryei/atrui/internal/sandbox"
)

// The toolbox is everything the gateway agent can DO to the project. An HTTP
// model cannot touch files by itself, so we give it four small tools. They are
// deliberately narrow:
//
//   - it can only look at and write files inside its own worktree;
//   - it can only WRITE inside the ticket's file scope;
//   - it can only run one command: the ticket's acceptance check.
//
// Every tool answers with plain text. A failure is returned as text too (never
// as a Go error) so the model can read it and correct itself.

const (
	maxReadBytes    = 500_000 // what one read_file call returns (enough for full OpenAPI specs)
	maxWriteBytes   = 250_000 // the biggest content one write_file call accepts
	maxListEntries  = 1000
	maxCheckOutput  = 2500
	checkTimeout    = 2 * time.Minute
	toolErrorPrefix = "error: "
)

// toolSpec is how a tool is described to the model.
type toolSpec struct {
	Type     string `json:"type"`
	Function struct {
		Name        string         `json:"name"`
		Description string         `json:"description"`
		Parameters  map[string]any `json:"parameters"`
	} `json:"function"`
}

func newToolSpec(name, description string, properties map[string]any, required ...string) toolSpec {
	var spec toolSpec
	spec.Type = "function"
	spec.Function.Name = name
	spec.Function.Description = description
	spec.Function.Parameters = map[string]any{"type": "object", "properties": properties, "required": required}
	return spec
}

// toolbox is the set of tools for one run.
type toolbox struct {
	root  string   // the worktree
	scope []string // where writing is allowed
	check string   // the acceptance command, may be empty
	// gate, when set, limits how many checks run at once (see Gate).
	gate Gate
	// progress, when set, hears about every file written and check run.
	progress ProgressFunc

	// exits records the exit code of every check, in order, so Go (not the
	// model's own account) decides whether the work ended on a failure.
	exitsMu sync.Mutex
	exits   []int
	// writes counts the files the model has written, so the run loop can tell
	// an agent that stopped without saving anything from one that finished.
	writes int
}

// recordWrite notes that one file was written.
func (t *toolbox) recordWrite() {
	t.exitsMu.Lock()
	defer t.exitsMu.Unlock()
	t.writes++
}

// filesWritten is how many files the model has written so far.
func (t *toolbox) filesWritten() int {
	t.exitsMu.Lock()
	defer t.exitsMu.Unlock()
	return t.writes
}

// recordExit adds one check's exit code (-1: it could not finish).
func (t *toolbox) recordExit(code int) {
	t.exitsMu.Lock()
	defer t.exitsMu.Unlock()
	t.exits = append(t.exits, code)
}

// checkExits returns a copy of the recorded exit codes.
func (t *toolbox) checkExits() []int {
	t.exitsMu.Lock()
	defer t.exitsMu.Unlock()
	return slices.Clone(t.exits)
}

func newToolbox(workDir string, scope []string, check string) *toolbox {
	return &toolbox{root: workDir, scope: scope, check: check}
}

// withGate makes the toolbox wait on gate before running a check.
func (t *toolbox) withGate(gate Gate) *toolbox {
	t.gate = gate
	return t
}

// withProgress makes the toolbox tell f about files written and checks run.
func (t *toolbox) withProgress(f ProgressFunc) *toolbox {
	t.progress = f
	return t
}

func (t *toolbox) specs() []toolSpec {
	str := func(desc string) map[string]any { return map[string]any{"type": "string", "description": desc} }
	specs := []toolSpec{
		newToolSpec("list_files", "List the files and folders in a folder of the project.",
			map[string]any{"path": str("Folder, relative to the project root. Default: the root.")}),
		newToolSpec("read_file", "Read a text file. Long files are cut; use offset to read further.",
			map[string]any{
				"path":   str("File, relative to the project root."),
				"offset": map[string]any{"type": "integer", "description": "Byte to start reading from. Default 0."},
			}, "path"),
		newToolSpec("write_file", "Create or replace a file, or add to the end of it. Only allowed inside: "+strings.Join(t.scope, ", ")+". Send long files in several calls with append=true.",
			map[string]any{
				"path":    str("File, relative to the project root."),
				"content": str("The text to write."),
				"append":  map[string]any{"type": "boolean", "description": "Add to the end of the file instead of replacing it."},
			}, "path", "content"),
	}
	if t.check != "" {
		specs = append(specs, newToolSpec("run_check", "Run the acceptance command that decides whether your work is accepted, and see its result.", map[string]any{}))
	}
	return specs
}

// call runs one tool and returns its answer as text.
func (t *toolbox) call(ctx context.Context, name, arguments string) string {
	var args struct {
		Path    string `json:"path"`
		Content string `json:"content"`
		Offset  int    `json:"offset"`
		Append  bool   `json:"append"`
	}
	if strings.TrimSpace(arguments) != "" {
		if err := json.Unmarshal([]byte(arguments), &args); err != nil {
			return toolErrorPrefix + "the arguments were not valid JSON: " + err.Error()
		}
	}

	var (
		out string
		err error
	)
	switch name {
	case "list_files":
		out, err = t.listFiles(args.Path)
	case "read_file":
		out, err = t.readFile(args.Path, args.Offset)
	case "write_file":
		out, err = t.writeFile(args.Path, args.Content, args.Append)
	case "run_check":
		out, err = t.runCheck(ctx)
	default:
		err = fmt.Errorf("there is no tool called %q", name)
	}
	if err != nil {
		return toolErrorPrefix + err.Error()
	}
	return out
}

// resolve turns a path given by the model into a safe path inside the
// worktree. It rejects absolute paths, "..", the .git folder and secret files,
// and follows symbolic links to make sure none of them leads outside.
func (t *toolbox) resolve(p string) (abs, rel string, err error) {
	if strings.ContainsRune(p, 0) {
		return "", "", errors.New("the path is not valid")
	}
	p = strings.ReplaceAll(p, "\\", "/")
	if path.IsAbs(p) || filepath.IsAbs(p) {
		return "", "", errors.New("use a path relative to the project root, not an absolute one")
	}
	rel = path.Clean(p)
	if rel == ".." || strings.HasPrefix(rel, "../") {
		return "", "", errors.New("the path leaves the project")
	}
	for _, part := range strings.Split(rel, "/") {
		lower := strings.ToLower(part)
		if lower == ".git" || lower == ".atrui" || strings.HasPrefix(lower, ".env") {
			return "", "", fmt.Errorf("%q is off limits", part)
		}
	}

	abs = filepath.Join(t.root, filepath.FromSlash(rel))
	if err := t.insideRoot(abs); err != nil {
		return "", "", err
	}
	return abs, rel, nil
}

// insideRoot checks, walking each path segment with os.Lstat and resolving
// symbolic links, that p stays within the worktree. Dangling symlinks are
// refused so writes cannot create files outside the project.
func (t *toolbox) insideRoot(p string) error {
	root, err := filepath.EvalSymlinks(t.root)
	if err != nil {
		return fmt.Errorf("the project folder is not readable: %w", err)
	}
	rel, err := filepath.Rel(t.root, p)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return errors.New("the path leads outside the project")
	}
	if rel == "." {
		return nil
	}
	cur := t.root
	for _, seg := range strings.Split(rel, string(filepath.Separator)) {
		if seg == "" || seg == "." {
			continue
		}
		cur = filepath.Join(cur, seg)
		info, err := os.Lstat(cur)
		if errors.Is(err, os.ErrNotExist) {
			break
		}
		if err != nil {
			return fmt.Errorf("the path is not readable: %w", err)
		}
		if info.Mode()&os.ModeSymlink != 0 {
			real, err := filepath.EvalSymlinks(cur)
			if err != nil {
				return errors.New("the path leads outside the project")
			}
			if real != root && !strings.HasPrefix(real, root+string(filepath.Separator)) {
				return errors.New("the path leads outside the project")
			}
		}
	}
	return nil
}

// inScope reports whether rel (slash form, already cleaned) is a file the
// ticket may change.
//
// The scope a planner writes is a guess at which files a change needs, and it
// is often a little too narrow: a worker asked to change
// apps/cli/src/commands/convert.ts reasonably also writes the shared
// apps/cli/src/currency.ts it needs, and the currency.test.ts that proves it.
// Discarding those writes is how a finished task ends up reporting "0 file(s)
// written" and nothing to commit, so the money is spent and the work is lost.
//
// A file is therefore in scope when any of these hold, and out of scope
// otherwise:
//
//  1. it matches the scope exactly, or sits under a folder in the scope;
//  2. it is a test file for a file in the scope, wherever it lives;
//  3. it is in the same folder as a file in the scope (the same package);
//  4. it is in the folder that holds a file in the scope's folder, which is
//     where a module keeps the helpers its subfolders share.
//
// Protected paths are never in scope, whatever the rules above say: a worker
// must not be able to reach a secret or Atrui's own state by widening a scope.
func (t *toolbox) inScope(rel string) bool {
	if protectedPath(rel) {
		return false
	}
	for _, s := range t.scope {
		s = path.Clean(strings.ReplaceAll(s, "\\", "/"))
		if s == "." || s == rel || strings.HasPrefix(rel, s+"/") {
			return true
		}
		if isTestFor(rel, s) {
			return true
		}
		// The two folder rules only apply to a file inside a folder. At the
		// repository root "the same folder" is the whole repository, which is
		// not a package and would let a ticket reach anything.
		dir := path.Dir(s)
		if dir == "." {
			continue
		}
		if sameFolder(rel, dir) {
			return true
		}
		if parent := path.Dir(dir); parent != "." && sameFolder(rel, parent) {
			return true
		}
	}
	return false
}

// protectedPath is true for the paths a worker may never write, however wide
// its scope: secrets, git's own folder, and Atrui's state.
func protectedPath(rel string) bool {
	for _, part := range strings.Split(rel, "/") {
		lower := strings.ToLower(part)
		switch {
		case lower == ".git", lower == ".atrui", lower == ".gitmodules":
			return true
		case strings.HasPrefix(lower, ".env"):
			return true
		}
	}
	return false
}

// sameFolder is true when rel sits directly in dir.
func sameFolder(rel, dir string) bool {
	dir = path.Clean(dir)
	if dir == "." || dir == "/" {
		return !strings.Contains(rel, "/")
	}
	return path.Dir(rel) == dir
}

// testMarkers are the ways projects name the tests for a file. Go writes
// currency_test.go, JavaScript and TypeScript write currency.test.ts or
// currency.spec.ts, and Python writes test_currency.py.
var testMarkers = []string{"_test", ".test", ".spec", "_spec", "-test", "-spec"}

// isTestFor is true when rel is a test file for the file scoped. The folder is
// not compared, because a project may keep its tests beside the code or in a
// __tests__ folder, and both are the same test.
func isTestFor(rel, scoped string) bool {
	stem := strings.TrimSuffix(path.Base(rel), path.Ext(rel))
	marked := false
	for _, marker := range testMarkers {
		if trimmed, ok := strings.CutSuffix(stem, marker); ok {
			stem, marked = trimmed, true
			break
		}
	}
	if trimmed, ok := strings.CutPrefix(stem, "test_"); ok {
		stem, marked = trimmed, true
	}
	if !marked || stem == "" {
		return false
	}
	return stem == strings.TrimSuffix(path.Base(scoped), path.Ext(scoped))
}

func (t *toolbox) listFiles(p string) (string, error) {
	if strings.TrimSpace(p) == "" {
		p = "."
	}
	_, rel, err := t.resolve(p)
	if err != nil {
		return "", err
	}
	root, err := os.OpenRoot(t.root)
	if err != nil {
		return "", fmt.Errorf("cannot open project root: %w", err)
	}
	defer root.Close()
	dir, err := root.Open(rel)
	if err != nil {
		return "", fmt.Errorf("cannot list %s: %w", p, err)
	}
	defer dir.Close()
	entries, err := dir.ReadDir(-1)
	if err != nil {
		return "", fmt.Errorf("cannot list %s: %w", p, err)
	}
	var names []string
	for _, e := range entries {
		lower := strings.ToLower(e.Name())
		if lower == ".git" || lower == ".atrui" || strings.HasPrefix(lower, ".env") {
			continue
		}
		name := e.Name()
		if e.IsDir() {
			name += "/"
		}
		names = append(names, name)
	}
	sort.Strings(names)
	if len(names) == 0 {
		return "(empty)", nil
	}
	if len(names) > maxListEntries {
		extra := len(names) - maxListEntries
		names = append(names[:maxListEntries], fmt.Sprintf("... and %d more", extra))
	}
	return strings.Join(names, "\n"), nil
}

func (t *toolbox) readFile(p string, offset int) (string, error) {
	_, rel, err := t.resolve(p)
	if err != nil {
		return "", err
	}
	if secretName.MatchString(path.Base(rel)) {
		return "", fmt.Errorf("%q is off limits", rel)
	}
	root, err := os.OpenRoot(t.root)
	if err != nil {
		return "", fmt.Errorf("cannot open project root: %w", err)
	}
	defer root.Close()
	data, err := root.ReadFile(rel)
	if err != nil {
		return "", fmt.Errorf("cannot read %s: %w", p, err)
	}
	data, _ = redact(data)
	if offset < 0 || offset > len(data) {
		return "", fmt.Errorf("offset %d is outside the file (%d bytes)", offset, len(data))
	}
	chunk := data[offset:]
	if len(chunk) > maxReadBytes {
		next := offset + maxReadBytes
		return string(chunk[:maxReadBytes]) + fmt.Sprintf("\n[cut: file has %d bytes; call again with offset=%d for more]", len(data), next), nil
	}
	return string(chunk), nil
}

func (t *toolbox) writeFile(p, content string, appendTo bool) (string, error) {
	abs, rel, err := t.resolve(p)
	if err != nil {
		return "", err
	}
	if !t.inScope(rel) {
		return "", fmt.Errorf("%s is outside the files you may change (%s)", rel, strings.Join(t.scope, ", "))
	}
	if len(content) > maxWriteBytes {
		return "", fmt.Errorf("content is %d bytes; send at most %d per call and use append=true for the rest", len(content), maxWriteBytes)
	}
	root, err := os.OpenRoot(t.root)
	if err != nil {
		return "", fmt.Errorf("cannot open project root: %w", err)
	}
	defer root.Close()
	if dir := path.Dir(rel); dir != "." {
		if err := root.MkdirAll(dir, 0o755); err != nil {
			return "", fmt.Errorf("cannot create the folder: %w", err)
		}
	}
	if err := t.insideRoot(abs); err != nil { // the new folder could itself be a link
		return "", err
	}

	// What the file held before, so the live view can say "+12 -3".
	var before []byte
	if t.progress != nil && !appendTo {
		before, _ = root.ReadFile(rel)
	}

	flags := os.O_WRONLY | os.O_CREATE | os.O_TRUNC
	if appendTo {
		flags = os.O_WRONLY | os.O_CREATE | os.O_APPEND
	}
	file, err := root.OpenFile(rel, flags, 0o644)
	if err != nil {
		return "", fmt.Errorf("cannot write %s: %w", rel, err)
	}
	if _, err := file.WriteString(content); err != nil {
		file.Close()
		return "", fmt.Errorf("cannot write %s: %w", rel, err)
	}
	if err := file.Close(); err != nil {
		return "", err
	}
	added, removed := lineChange(before, []byte(content))
	t.progress.report(Progress{Kind: ProgressFile, Path: rel, Added: added, Removed: removed, Step: "Wrote " + rel})
	t.recordWrite()
	return fmt.Sprintf("wrote %d bytes to %s", len(content), rel), nil
}

// runCheck runs the acceptance command and reports how it went. Pure Go only:
// CGO is switched off, as in the real acceptance gate.
func (t *toolbox) runCheck(ctx context.Context) (string, error) {
	if t.check == "" {
		return "", errors.New("no check command is configured for this ticket")
	}
	// Wait for a free place BEFORE the clock starts, so time spent queueing
	// does not eat into the check's own time limit.
	if t.gate != nil {
		release, err := t.gate.Acquire(ctx)
		if err != nil {
			return "", fmt.Errorf("could not get a place to run the check: %w", err)
		}
		defer release()
	}
	ctx, cancel := context.WithTimeout(ctx, checkTimeout)
	defer cancel()
	t.progress.report(Progress{Kind: ProgressCheck, Step: "Running the tests"})

	var cmd *exec.Cmd
	if runtime.GOOS == "windows" {
		cmd = exec.CommandContext(ctx, "cmd", "/C", t.check)
	} else {
		cmd = exec.CommandContext(ctx, "sh", "-c", t.check)
	}
	cmd.Dir = t.root
	cmd.Env = sandbox.ScrubbedEnv("CGO_ENABLED=0")
	cmd.WaitDelay = 3 * time.Second
	output, err := cmd.CombinedOutput()

	tail := string(output)
	if len(tail) > maxCheckOutput {
		tail = "..." + tail[len(tail)-maxCheckOutput:]
	}
	var exitErr *exec.ExitError
	switch {
	case err == nil:
		t.recordExit(0)
		t.progress.report(Progress{Kind: ProgressCheck, Done: true, OK: true, Step: "Tests passed", Tail: lastLines(tail, 6)})
		return "check passed (exit 0)\n" + tail, nil
	case errors.As(err, &exitErr):
		t.recordExit(exitErr.ExitCode())
		t.progress.report(Progress{Kind: ProgressCheck, Done: true, Step: "Tests failed", Tail: lastLines(tail, 6)})
		return fmt.Sprintf("check FAILED (exit %d)\n%s", exitErr.ExitCode(), tail), nil
	default:
		t.recordExit(-1)
		return "", fmt.Errorf("could not run the check: %w", err)
	}
}

// lastLines keeps the last n lines of text, for a short look at a check's end.
func lastLines(text string, n int) string {
	lines := strings.Split(strings.TrimSpace(text), "\n")
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return strings.Join(lines, "\n")
}
