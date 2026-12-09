package harness

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"
	"unicode/utf8"
)

// An AgentRun run does its work on AgentRun's own machine, not in the ticket's
// git worktree. So the worktree has to be sent up before the run and the
// result brought back after it:
//
//	up:   the files the ticket may change, as they are now (so the agent can
//	      edit them), plus one read-only file, ATRUI_CONTEXT.md, that holds the
//	      rest of the project's small text files for reference.
//	down: only the files inside the ticket's file scope. Anything else the
//	      agent wrote is ignored, so a run can never touch files its ticket was
//	      not given.
//
// The ticket's own acceptance command still runs locally afterwards. It, not
// the agent, decides whether the work is accepted.

const (
	// contextFileName is the read-only bundle sent with every run.
	contextFileName = "ATRUI_CONTEXT.md"

	maxScopeFiles     = 40        // files the ticket may change that are sent up
	maxScopeFileBytes = 256 << 10 // the biggest one of them
	maxScopeTotal     = 2 << 20   // all of them together
	maxContextFile    = 48 << 10  // the biggest file put in the context bundle
	maxContextTotal   = 192 << 10 // the whole bundle
	maxFetchFiles     = 60        // files brought back
	maxFetchBytes     = 1 << 20   // the biggest one of them
)

// skippedDirs are folders that are never sent: build output, other people's
// code, and Atrui's own working folders.
var skippedDirs = map[string]bool{
	"node_modules": true, "vendor": true, "worktrees": true,
	"bin": true, "dist": true, "build": true, "profiles": true,
}

// secretName matches file names that usually hold secrets.
var secretName = regexp.MustCompile(`(?i)(\.pem|\.key|\.p12|\.pfx|\.db|\.sqlite|\.db-wal|\.db-shm)$|^id_(rsa|dsa|ecdsa|ed25519)`)

// projectFile is one file read from the worktree.
type projectFile struct {
	rel  string // slash-separated, relative to the worktree
	data []byte
}

// uploads is what is sent with a run.
type uploads struct {
	scoped   []projectFile // files the ticket may change
	context  []byte        // the content of ATRUI_CONTEXT.md; empty when nothing qualified
	redacted []string      // files in which a secret-looking value was hidden before sending
	// marks maps each redacted file to the markers used in it and the real
	// values they stand for, so the files can be restored when they come back.
	marks  map[string]map[string]string
	unsent []string // files the ticket may change that did not fit in the run's file allowance
}

// maxInlineBytes is the most file text that is put inside a run's own message
// when the file upload service is not working. Beyond it the message would
// grow too large to be worth sending, so the ticket waits for the service.
const maxInlineBytes = 64 << 10

// fitsInline is true when the files the ticket may change are small enough to
// travel inside the run's message. The read-only context bundle is never sent
// that way.
func (u uploads) fitsInline() bool {
	total := 0
	for _, f := range u.scoped {
		total += len(f.data)
	}
	return total <= maxInlineBytes
}

// fitTo makes the upload fit the number of files a run may carry. The files a
// ticket may change come first, those the ticket text names before the rest,
// with one place kept for the read-only context bundle. Files that do not fit
// are listed in unsent: the agent is told their names, and anything it writes
// under them is not accepted, so a file it never saw cannot be overwritten.
func (u uploads) fitTo(limit int, ticketText string) uploads {
	if limit <= 0 {
		limit = defaultMaxFiles
	}
	room := limit
	if len(u.context) > 0 && room > 1 {
		room-- // the context bundle takes one place
	} else if len(u.context) > 0 {
		u.context = nil
	}
	if len(u.scoped) <= room {
		return u
	}
	ranked := slices.Clone(u.scoped)
	text := strings.ToLower(ticketText)
	named := func(f projectFile) bool {
		return strings.Contains(text, strings.ToLower(f.rel)) || strings.Contains(text, strings.ToLower(path.Base(f.rel)))
	}
	slices.SortStableFunc(ranked, func(a, b projectFile) int {
		switch {
		case named(a) && !named(b):
			return -1
		case !named(a) && named(b):
			return 1
		}
		return strings.Compare(a.rel, b.rel)
	})
	u.scoped = ranked[:room]
	for _, f := range ranked[room:] {
		u.unsent = append(u.unsent, f.rel)
	}
	slices.Sort(u.unsent)
	return u
}

// gatherUploads reads the files to send. It never fails because of one odd
// file; such a file is left out.
func gatherUploads(root string, scope []string) (uploads, error) {
	var up uploads
	files, err := candidateFiles(root)
	if err != nil {
		return up, err
	}
	toolbox := newToolbox(root, scope, "")

	var others []projectFile
	scopedBytes := 0
	for _, rel := range files {
		data, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(rel)))
		if err != nil || !utf8.Valid(data) || bytes.IndexByte(data, 0) >= 0 {
			continue // unreadable or not text
		}
		if hidden, marks := redact(data); marks != nil {
			data = hidden
			up.redacted = append(up.redacted, rel)
			if up.marks == nil {
				up.marks = map[string]map[string]string{}
			}
			up.marks[rel] = marks
		}
		if toolbox.inScope(rel) {
			if len(data) <= maxScopeFileBytes && len(up.scoped) < maxScopeFiles && scopedBytes+len(data) <= maxScopeTotal {
				up.scoped = append(up.scoped, projectFile{rel, data})
				scopedBytes += len(data)
			}
			continue
		}
		if len(data) <= maxContextFile {
			others = append(others, projectFile{rel, data})
		}
	}
	up.context = contextBundle(others)
	return up, nil
}

// candidateFiles lists the project's regular files in a steady order, leaving
// out hidden files, symbolic links, build folders and file names that usually
// hold secrets.
func candidateFiles(root string) ([]string, error) {
	var out []string
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil // a folder we cannot read is simply skipped
		}
		name := d.Name()
		if p != root && (strings.HasPrefix(name, ".") || (d.IsDir() && skippedDirs[name])) {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if d.IsDir() || !d.Type().IsRegular() || secretName.MatchString(name) {
			return nil
		}
		rel, err := filepath.Rel(root, p)
		if err != nil {
			return nil
		}
		out = append(out, filepath.ToSlash(rel))
		return nil
	})
	return out, err
}

// brandKitName is the project's brand file. When a project has one, every
// agent sees it, so interface work uses the same colours, fonts and tone.
const brandKitName = "BRAND_KIT.md"

// contextBundle writes the reference file. The project's top-level files come
// first (go.mod, README and the like), then the files named interface.go,
// which describe how each package is meant to be used, then the rest.
func contextBundle(files []projectFile) []byte {
	if len(files) == 0 {
		return nil
	}
	rank := func(rel string) int {
		switch {
		case rel == brandKitName:
			return -1 // the brand rules always make it in, whatever else is large
		case !strings.Contains(rel, "/"):
			return 0
		case path.Base(rel) == "interface.go":
			return 1
		}
		return 2
	}
	sort.SliceStable(files, func(i, j int) bool { return rank(files[i].rel) < rank(files[j].rel) })

	var b bytes.Buffer
	b.WriteString("# Project files, for reading only\n\n" +
		"This file lists other files of the project so that you can see how the code fits together.\n" +
		"Do not edit it and do not copy it. Change only the files your task allows.\n")
	used := b.Len()
	for _, f := range files {
		entry := fmt.Sprintf("\n===== %s =====\n%s\n", f.rel, strings.TrimRight(string(f.data), "\n"))
		if used+len(entry) > maxContextTotal {
			continue // a smaller file later on may still fit
		}
		b.WriteString(entry)
		used += len(entry)
	}
	return b.Bytes()
}

// sendUploads sends every file and returns their ids, in the order sent.
func sendUploads(ctx context.Context, c *arClient, up uploads) ([]string, error) {
	all := append([]projectFile(nil), up.scoped...)
	if len(up.context) > 0 {
		all = append(all, projectFile{contextFileName, up.context})
	}
	ids := make([]string, 0, len(all))
	for _, f := range all {
		sum := sha256.Sum256(f.data)
		id, err := c.uploadFile(ctx, f.rel, f.data, hex.EncodeToString(sum[:]))
		if err != nil {
			return nil, fmt.Errorf("send %s: %w", f.rel, err)
		}
		ids = append(ids, id)
	}
	return ids, nil
}

// syncReport says what bringing a run's files back did.
type syncReport struct {
	written   []string // files created or changed in the worktree
	unchanged int      // files the run wrote that were already identical
	ignored   []string // files outside the file scope, left alone
}

func (r syncReport) String() string {
	parts := []string{fmt.Sprintf("%d file(s) written", len(r.written))}
	if len(r.written) > 0 {
		parts[0] += " (" + strings.Join(r.written, ", ") + ")"
	}
	if r.unchanged > 0 {
		parts = append(parts, fmt.Sprintf("%d unchanged", r.unchanged))
	}
	if len(r.ignored) > 0 {
		parts = append(parts, fmt.Sprintf("%d outside the file scope ignored (%s)", len(r.ignored), strings.Join(r.ignored, ", ")))
	}
	return strings.Join(parts, "; ")
}

// fetchChanges brings back the files a finished run wrote. AgentRun lists a
// run's files only after it has finished copying them, so the list is asked
// for again until it says it is complete or wait has passed.
func fetchChanges(ctx context.Context, c *arClient, runID, root string, scope []string, wait, every time.Duration) (syncReport, error) {
	return fetchChangesExcept(ctx, c, runID, root, scope, nil, wait, every)
}

// fetchChangesExcept is fetchChanges that also leaves alone the files in
// unsent: files the agent was never shown, which it must not replace.
func fetchChangesExcept(ctx context.Context, c *arClient, runID, root string, scope, unsent []string, wait, every time.Duration) (syncReport, error) {
	return fetchChangesReporting(ctx, c, runID, root, scope, unsent, wait, every, nil)
}

// fetchChangesReporting is fetchChangesExcept that tells progress about every
// file it writes into the worktree.
func fetchChangesReporting(ctx context.Context, c *arClient, runID, root string, scope, unsent []string, wait, every time.Duration, progress ProgressFunc) (syncReport, error) {
	return fetchChangesRestoring(ctx, c, runID, root, scope, unsent, wait, every, progress, nil)
}

// fetchChangesRestoring is fetchChangesReporting that also puts back the real
// values behind the markers of files that were redacted before sending.
func fetchChangesRestoring(ctx context.Context, c *arClient, runID, root string, scope, unsent []string, wait, every time.Duration, progress ProgressFunc, marks map[string]map[string]string) (syncReport, error) {
	var report syncReport
	list, err := listWhenComplete(ctx, c, runID, wait, every)
	if err != nil {
		return report, err
	}

	toolbox := newToolbox(root, scope, "").withProgress(progress)
	plain := make(map[string]bool, len(list.Files))
	for _, f := range list.Files {
		plain[path.Clean(f.Path)] = true
	}
	for _, f := range list.Files {
		remote := path.Clean(f.Path)
		rel := remote
		fromInputs := false
		if inner, ok := strings.CutPrefix(remote, "inputs/"); ok {
			// AgentRun keeps its own copy of every file Atrui sent up under
			// inputs/. An agent that edits that copy instead of the file
			// itself still did the work, so it is read as the real file,
			// unless the agent also wrote the file at its real place.
			if plain[inner] || !toolbox.inScope(inner) {
				continue
			}
			rel, fromInputs = inner, true
		}
		switch {
		case rel == contextFileName || hidden(rel):
			continue
		case !toolbox.inScope(rel) || slices.Contains(unsent, rel):
			report.ignored = append(report.ignored, rel)
			continue
		case len(report.written)+report.unchanged >= maxFetchFiles:
			return report, fmt.Errorf("the run wrote more than %d files inside its scope; none were accepted", maxFetchFiles)
		}
		changed, err := fetchOne(ctx, c, runID, toolbox, remote, rel, marks[rel])
		if err != nil {
			return report, err
		}
		switch {
		case changed:
			report.written = append(report.written, rel)
		case !fromInputs: // an untouched input copy is not the agent's work
			report.unchanged++
		}
	}
	sort.Strings(report.written)
	sort.Strings(report.ignored)
	return report, nil
}

// hidden is true for a path with a segment that starts with a dot.
func hidden(rel string) bool {
	for _, part := range strings.Split(rel, "/") {
		if strings.HasPrefix(part, ".") {
			return true
		}
	}
	return false
}

func listWhenComplete(ctx context.Context, c *arClient, runID string, wait, every time.Duration) (runFiles, error) {
	deadline := time.Now().Add(wait)
	for {
		list, err := c.listRunFiles(ctx, runID)
		if err != nil {
			return list, fmt.Errorf("list the run's files: %w", err)
		}
		if list.Complete {
			if list.Truncated {
				return list, errors.New("AgentRun cut the run's file list short, so the result cannot be trusted")
			}
			return list, nil
		}
		if time.Now().After(deadline) {
			return list, errors.New("AgentRun had not finished copying the run's files in time")
		}
		select {
		case <-ctx.Done():
			return list, ctx.Err()
		case <-time.After(every):
		}
	}
}

// fetchOne downloads one in-scope file and writes it into the worktree with
// the same safety checks a tool call from the gateway agent gets: a path that
// leaves the worktree, hides in a link, or is off limits is refused. It
// reports whether the file's content changed.
func fetchOne(ctx context.Context, c *arClient, runID string, toolbox *toolbox, remote, rel string, marks map[string]string) (bool, error) {
	abs, clean, err := toolbox.resolve(rel)
	if err != nil {
		return false, fmt.Errorf("refusing %s: %w", rel, err)
	}
	if protectedPath(clean) {
		return false, fmt.Errorf("refusing %s: path is off limits", clean)
	}
	data, err := c.readRunFile(ctx, runID, remote, maxFetchBytes)
	if err != nil {
		return false, fmt.Errorf("fetch %s: %w", remote, err)
	}
	data = restore(data, marks)
	root, err := os.OpenRoot(toolbox.root)
	if err != nil {
		return false, fmt.Errorf("open worktree root: %w", err)
	}
	defer root.Close()
	existing, readErr := root.ReadFile(clean)
	if readErr == nil && bytes.Equal(existing, data) {
		return false, nil
	}
	if dir := path.Dir(clean); dir != "." {
		if err := root.MkdirAll(dir, 0o755); err != nil {
			return false, fmt.Errorf("create the folder for %s: %w", clean, err)
		}
	}
	if err := toolbox.insideRoot(abs); err != nil { // the new folder could itself be a link
		return false, fmt.Errorf("refusing %s: %w", clean, err)
	}
	if info, lerr := root.Lstat(clean); lerr == nil && info.Mode()&os.ModeSymlink != 0 {
		return false, fmt.Errorf("refusing %s: symlink write is not allowed", clean)
	}
	if err := root.WriteFile(clean, data, 0o644); err != nil {
		return false, fmt.Errorf("write %s: %w", clean, err)
	}
	added, removed := lineChange(existing, data)
	toolbox.progress.report(Progress{Kind: ProgressFile, Path: clean, Added: added, Removed: removed, Step: "Wrote " + clean})
	return true, nil
}
