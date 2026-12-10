package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/koryei/atrui/internal/blackboard"
)

// The checks here cost nothing: they run the project's own build and tests and
// read what the goal's commits changed. They give the audit and the final
// quality check facts to go on, and they find the things a reviewer must not be
// trusted to notice (a TODO left behind, a file nothing uses).

// qaChecks is what the build and the whole test suite did on one commit.
type qaChecks struct {
	SHA string
	// BuildRan and TestsRan are false when the project has no such command.
	BuildRan, BuildOK bool
	BuildOutput       string
	TestsRan, TestsOK bool
	TestOutput        string
}

// failed is true when the build or the tests ran and did not pass.
func (c qaChecks) failed() bool {
	return (c.BuildRan && !c.BuildOK) || (c.TestsRan && !c.TestsOK)
}

// output is everything the build and the tests printed.
func (c qaChecks) output() string { return c.BuildOutput + "\n" + c.TestOutput }

// failureText is what the failing step printed, for the reviewer and the notes.
func (c qaChecks) failureText() string {
	switch {
	case c.BuildRan && !c.BuildOK:
		return "The build failed:\n" + tailOf(c.BuildOutput, 1800)
	case c.TestsRan && !c.TestsOK:
		return "The tests failed:\n" + tailOf(c.TestOutput, 1800)
	}
	return ""
}

// projectBuild is the command that builds the project, found from what it is
// made of, or "" when Atrui does not know one. A project that has no build step
// (a plain script folder) is not penalised for it.
func projectBuild(dir string) string {
	switch {
	case exists(filepath.Join(dir, "go.mod")):
		return "go build ./..."
	case hasNpmScript(filepath.Join(dir, "package.json"), "build"):
		if manager := nodeManager(dir); manager != "npm" {
			return manager + " run build"
		}
		return "npm run build"
	case isRustProject(dir):
		return rustBuild(dir)
	}
	return ""
}

// hasNpmScript is true when package.json defines the named script.
func hasNpmScript(file, name string) bool {
	data, err := os.ReadFile(file)
	if err != nil {
		return false
	}
	var pkg struct {
		Scripts map[string]string `json:"scripts"`
	}
	return json.Unmarshal(data, &pkg) == nil && strings.TrimSpace(pkg.Scripts[name]) != ""
}

// runQAChecks builds the project and runs its whole test suite on one commit, in
// the kept checkout the stage verification also uses.
func (o *orchestrator) runQAChecks(ctx context.Context, sha string) (qaChecks, error) {
	if o.cfg.QARun != nil {
		return o.cfg.QARun(ctx, sha)
	}
	checks := qaChecks{SHA: sha}
	release, err := o.testGate.Acquire(ctx)
	if err != nil {
		return checks, err
	}
	defer release()
	o.verifyDirMu.Lock()
	defer o.verifyDirMu.Unlock()
	dir, err := o.verifyCheckout(ctx, sha)
	if err != nil {
		return checks, err
	}
	setup, build, tests := o.cfg.FullSetup, projectBuild(o.repo), o.cfg.FullCheck
	if tests == "" {
		tests = projectCheck(o.repo)
	}
	if setup == "" {
		setup = projectSetup(o.repo)
	}
	if setup != "" {
		if out, err := runShellIn(ctx, dir, setup); err != nil {
			// Without its dependencies nothing can be built or tested.
			checks.BuildRan, checks.BuildOutput = true, "Installing the project's dependencies failed:\n"+out
			return checks, nil
		}
	}
	if build != "" {
		checks.BuildRan = true
		checks.BuildOutput, err = runShellIn(ctx, dir, build)
		checks.BuildOK = err == nil
	}
	if tests != "" && (!checks.BuildRan || checks.BuildOK) {
		checks.TestsRan = true
		checks.TestOutput, err = runShellIn(ctx, dir, tests)
		checks.TestsOK = err == nil
	}
	if ctx.Err() != nil {
		return checks, ctx.Err()
	}
	return checks, nil
}

var (
	warningLine = regexp.MustCompile(`(?i)\bwarning\b`)
	// noisyWarning is the kind of warning a task cannot fix: a dependency being
	// out of date, or a count of zero.
	noisyWarning = regexp.MustCompile(`(?i)^\s*(npm|pnpm|yarn)\b.*\bwarn|deprecated|\b0 warnings?\b|warnings?: 0\b`)
)

// maxWarnings is how many warning lines are kept.
const maxWarnings = 10

// warningsIn lists the warnings a build or test run printed, leaving out the
// ones no task could fix.
func warningsIn(output string) []string {
	var found []string
	for _, line := range strings.Split(output, "\n") {
		if line = strings.TrimSpace(line); line != "" && warningLine.MatchString(line) && !noisyWarning.MatchString(line) {
			found = append(found, shorten(line, 200))
			if len(found) == maxWarnings {
				break
			}
		}
	}
	return found
}

// leftover is something a finished goal should not contain.
type leftover struct {
	File string
	// Line is the text found, or for an unused file, a sentence about it.
	Line string
}

var leftoverMark = regexp.MustCompile(`(?i)\b(TODO|FIXME|XXX|HACK)\b|not implemented|unimplemented|todo!\(\)|lorem ipsum|coming soon|under construction|placeholder text|replace (this|me)\b`)

// skippedForLeftovers are files whose contents are not the product: tests,
// fixtures, notes, lockfiles and Atrui's own folder.
func skippedForLeftovers(file string) bool {
	lower := strings.ToLower(filepath.ToSlash(file))
	for _, part := range []string{"_test.go", ".test.", ".spec.", "/testdata/", "/__tests__/", "/fixtures/", "/node_modules/", "/vendor/", ".atrui/", "/docs/"} {
		if strings.Contains("/"+lower, part) {
			return true
		}
	}
	switch strings.ToLower(path.Ext(lower)) {
	case ".md", ".txt", ".lock", ".sum", ".svg", ".png", ".jpg", ".ico":
		return true
	}
	return strings.HasSuffix(lower, "package-lock.json")
}

// maxLeftovers keeps the list short enough to turn into a few tasks.
const maxLeftovers = 20

// scanLeftovers finds placeholder text and marks of unfinished work (TODO, "not
// implemented", lorem ipsum) that the goal's commits added and that are still
// in the project at tip.
func (o *orchestrator) scanLeftovers(ctx context.Context, shas []string, tip string) []leftover {
	seen := map[string]bool{}
	var found []leftover
	currentAtTip := map[string]string{} // file -> its text at tip, read once
	for _, sha := range shas {
		diff, err := o.run(ctx, "git", "show", "--format=", "--unified=0", sha)
		if err != nil {
			continue
		}
		file := ""
		for _, line := range strings.Split(diff, "\n") {
			switch {
			case strings.HasPrefix(line, "+++ b/"):
				file = strings.TrimPrefix(line, "+++ b/")
			case strings.HasPrefix(line, "+++"):
				file = ""
			case file != "" && strings.HasPrefix(line, "+") && leftoverMark.MatchString(line):
				if skippedForLeftovers(file) {
					continue
				}
				text := strings.TrimSpace(strings.TrimPrefix(line, "+"))
				key := file + "\x00" + text
				if seen[key] {
					continue
				}
				seen[key] = true
				if _, ok := currentAtTip[file]; !ok {
					content, _ := o.run(ctx, "git", "show", tip+":"+file)
					currentAtTip[file] = content
				}
				if strings.Contains(currentAtTip[file], text) { // an earlier wave may already have fixed it
					found = append(found, leftover{File: file, Line: shorten(text, 160)})
				}
			}
			if len(found) >= maxLeftovers {
				return found
			}
		}
	}
	return found
}

// components are the files that exist to be used by another file.
var componentExt = map[string]bool{".tsx": true, ".jsx": true, ".vue": true, ".svelte": true}

// entryNames and entryFolders are files a framework loads by itself, which
// nothing needs to import.
var (
	entryNames   = map[string]bool{"index": true, "main": true, "app": true, "page": true, "layout": true, "_app": true, "_document": true, "route": true, "error": true, "loading": true, "not-found": true}
	entryFolders = []string{"/pages/", "/app/", "/routes/", "/src/routes/"}
)

// unusedComponents finds interface files the goal added that no other file
// mentions: a component never mounted, which a person would see as a feature
// that is missing from the screen.
func (o *orchestrator) unusedComponents(ctx context.Context, shas []string, tip string) []leftover {
	var found []leftover
	seen := map[string]bool{}
	for _, sha := range shas {
		out, err := o.run(ctx, "git", "show", "--diff-filter=A", "--name-only", "--format=", sha)
		if err != nil {
			continue
		}
		for _, file := range strings.Fields(out) {
			base := strings.TrimSuffix(path.Base(file), path.Ext(file))
			if seen[file] || !componentExt[path.Ext(file)] || entryNames[strings.ToLower(base)] || skippedForLeftovers(file) {
				continue
			}
			seen[file] = true
			if inEntryFolder(file) {
				continue
			}
			if !o.stillAtTip(ctx, tip, file) || o.mentionedElsewhere(ctx, tip, base, file) {
				continue
			}
			found = append(found, leftover{File: file, Line: "the component " + base + " is never used by any other file, so it does not appear anywhere"})
		}
	}
	sort.Slice(found, func(i, j int) bool { return found[i].File < found[j].File })
	return found
}

func inEntryFolder(file string) bool {
	for _, folder := range entryFolders {
		if strings.Contains("/"+file, folder) {
			return true
		}
	}
	return false
}

// stillAtTip is true when the file still exists at the commit.
func (o *orchestrator) stillAtTip(ctx context.Context, tip, file string) bool {
	_, err := o.run(ctx, "git", "cat-file", "-e", tip+":"+file)
	return err == nil
}

// mentionedElsewhere is true when some other file at tip uses the name.
func (o *orchestrator) mentionedElsewhere(ctx context.Context, tip, name, own string) bool {
	// -e keeps a name that starts with a dash from being read as an option, and
	// keeps it from being read as a path either: it is only ever text to look
	// for.
	out, _ := o.run(ctx, "git", "grep", "-l", "-w", "-F", "-e", name, tip)
	for _, line := range strings.Split(out, "\n") {
		file := strings.TrimPrefix(strings.TrimSpace(line), tip+":")
		if file != "" && file != own && !skippedForLeftovers(file) {
			return true
		}
	}
	return false
}

// fileChange is one file a goal changed.
type fileChange struct {
	Path           string
	Added, Removed int
}

// maxChangedFiles keeps the list given to the reviewer short.
const maxChangedFiles = 100

// goalFiles lists the files the goal's commits changed, with how many lines each
// gained and lost, biggest changes first.
func (o *orchestrator) goalFiles(ctx context.Context, shas []string) []fileChange {
	totals := map[string]*fileChange{}
	for _, sha := range shas {
		out, err := o.run(ctx, "git", "show", "--numstat", "--format=", sha)
		if err != nil {
			continue
		}
		for _, line := range strings.Split(out, "\n") {
			fields := strings.Split(line, "\t")
			if len(fields) != 3 {
				continue
			}
			c := totals[fields[2]]
			if c == nil {
				c = &fileChange{Path: fields[2]}
				totals[fields[2]] = c
			}
			added, _ := strconv.Atoi(fields[0])
			removed, _ := strconv.Atoi(fields[1])
			c.Added, c.Removed = c.Added+added, c.Removed+removed
		}
	}
	list := make([]fileChange, 0, len(totals))
	for _, c := range totals {
		list = append(list, *c)
	}
	sort.Slice(list, func(i, j int) bool {
		if a, b := list[i].Added+list[i].Removed, list[j].Added+list[j].Removed; a != b {
			return a > b
		}
		return list[i].Path < list[j].Path
	})
	if len(list) > maxChangedFiles {
		list = list[:maxChangedFiles]
	}
	return list
}

// describeFiles writes the changed files for the reviewer.
func describeFiles(files []fileChange) string {
	var b strings.Builder
	for _, f := range files {
		fmt.Fprintf(&b, "%s (+%d -%d)\n", f.Path, f.Added, f.Removed)
	}
	return b.String()
}

// leftoverTickets turns leftovers into small fix tasks, one per file, so each
// task has one place to change and one thing to remove.
func leftoverTickets(found []leftover, max int) []blackboard.Ticket {
	byFile := map[string][]string{}
	var order []string
	for _, f := range found {
		if _, ok := byFile[f.File]; !ok {
			order = append(order, f.File)
		}
		byFile[f.File] = append(byFile[f.File], f.Line)
	}
	var tickets []blackboard.Ticket
	for _, file := range order {
		if len(tickets) == max {
			break
		}
		title := "Fix: finish " + path.Base(file) + " (" + shorten(byFile[file][0], 60) + ")"
		tickets = append(tickets, blackboard.Ticket{Title: title, Role: "dev", FileScope: []string{file}})
	}
	return tickets
}
