package main

import (
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/koryei/atrui/internal/blackboard"
)

// A project with thousands of tests can take minutes to run them all, and every
// planned task used to wait for that, even though a task only touches a few
// files. For such projects each task is checked quickly (the tests near its own
// files) and the whole suite runs once before anything is pushed (see
// stage_verify.go). The speed comes from running the full suite far less often,
// never from skipping it.

const (
	// quickGateMinTests is the size from which a project gets the quick check.
	quickGateMinTests = 500
	// quickCmdFile is a person's own quick command, one line in the project's
	// .atrui folder. "{files}" in it stands for the task's files. The word "off"
	// turns the quick check off for the project.
	quickCmdFile = "quick-cmd"
)

// quickCommand is the person's own quick command for a project, or "" when there
// is none. Like the test command, it is only used when it did not come with the
// repository: a project can carry a .atrui/quick-cmd of its own, and that would
// be a command of the repository's choosing running against the person's code.
func quickCommand(dir string) string {
	command, _ := trustedProjectCommand(dir, quickCmdFile)
	return command
}

// quickGateOn says whether a project's tasks get the quick check (and the full
// suite before a push instead).
func quickGateOn(dir string) bool {
	if line := quickCommand(dir); strings.EqualFold(line, "off") {
		return false
	}
	if projectCheck(dir) == "" {
		return false // nothing to run in full, so nothing to save
	}
	if quickCommand(dir) != "" {
		return true // the person gave a quick command: they want it
	}
	// A project with its own test command (test-cmd) chose how it is tested, so
	// only a quick command of its own makes it quick (handled above).
	if customCheck(dir) != "" {
		return false
	}
	return hasAutomaticQuickCheck(dir) && countTests(dir) >= quickGateMinTests
}

// readOneLine returns the first line of a small file, trimmed, or "".
func readOneLine(file string) string {
	data, err := os.ReadFile(file)
	if err != nil {
		return ""
	}
	line, _, _ := strings.Cut(strings.TrimSpace(string(data)), "\n")
	return strings.TrimSpace(line)
}

// quickCheckFor is the check for one task that touches scope: the person's
// quick command, or for a Go project the tests of the packages the files are
// in. It returns "" when no quick check is known, and the task then keeps the
// project's full command.
func quickCheckFor(dir string, scope []string) string {
	if custom := quickCommand(dir); custom != "" && !strings.EqualFold(custom, "off") {
		command := custom
		if strings.Contains(command, "{files}") {
			quoted := quoteValidScope(scope)
			if len(quoted) == 0 {
				return ""
			}
			command = strings.ReplaceAll(command, "{files}", strings.Join(quoted, " "))
		}
		return expandPackages(command, rustPackagesOf(dir, scope))
	}
	if isRustProject(dir) {
		return rustQuickCheck(dir, scope)
	}
	if !exists(filepath.Join(dir, "go.mod")) {
		return ""
	}
	packages := goPackagesOf(scope)
	if len(packages) == 0 {
		return ""
	}
	list := strings.Join(packages, " ")
	return "go vet " + list + " && go test " + list
}

func quoteValidScope(scope []string) []string {
	if len(scope) == 0 {
		return nil
	}
	out := make([]string, 0, len(scope))
	for _, entry := range scope {
		if strings.Contains(entry, "\\") {
			return nil
		}
		entry = filepath.ToSlash(entry)
		if !blackboard.ValidScopePath(entry) {
			return nil
		}
		out = append(out, "'"+strings.ReplaceAll(entry, "'", "'\\''")+"'")
	}
	return out
}

// goPackagesOf names the Go packages a scope touches, as "./folder" patterns. A
// scope that reaches the project's top folder or is not made of plain paths has
// no narrow answer, so none is returned.
func goPackagesOf(scope []string) []string {
	seen := map[string]bool{}
	for _, entry := range scope {
		if strings.Contains(entry, "\\") {
			return nil
		}
		entry = filepath.ToSlash(entry)
		if !blackboard.ValidScopePath(entry) {
			return nil
		}
		folder := strings.TrimSuffix(entry, "/")
		if !strings.HasSuffix(entry, "/") && path.Ext(entry) != "" {
			folder = path.Dir(entry)
		}
		if folder == "." || folder == "" {
			return nil
		}
		seen["./"+folder] = true
	}
	var list []string
	for p := range seen {
		list = append(list, p)
	}
	sort.Strings(list)
	return list
}

var (
	goTest   = regexp.MustCompile(`(?m)^func Test[A-Z_]`)
	jsTest   = regexp.MustCompile(`(?m)^\s*(it|test)(\.each\([^)]*\))?\s*\(`)
	rustTest = regexp.MustCompile(`#\[(tokio::)?test\]`)
)

// maxCountedFiles and maxCountedBytes keep the count quick on huge projects.
const (
	maxCountedFiles = 20000
	maxCountedBytes = 2 << 20
)

// countTests estimates how many tests a project has, by counting test
// functions in its test files. It is a rough size, not an exact number.
func countTests(dir string) int {
	total, files := 0, 0
	_ = filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		name := d.Name()
		if d.IsDir() {
			if p != dir && (strings.HasPrefix(name, ".") || name == "node_modules" || name == "vendor" || name == "dist" || name == "build" || name == "target" || name == "worktrees") {
				return filepath.SkipDir
			}
			return nil
		}
		var pattern *regexp.Regexp
		switch {
		case strings.HasSuffix(name, "_test.go"):
			pattern = goTest
		case isJSTestFile(name):
			pattern = jsTest
		case strings.HasSuffix(name, ".rs"):
			pattern = rustTest
		default:
			return nil
		}
		if files++; files > maxCountedFiles {
			return filepath.SkipAll
		}
		if info, err := d.Info(); err != nil || info.Size() > maxCountedBytes {
			return nil
		}
		if data, err := os.ReadFile(p); err == nil {
			total += len(pattern.FindAll(data, -1))
		}
		return nil
	})
	return total
}

func isJSTestFile(name string) bool {
	for _, mark := range []string{".test.", ".spec."} {
		if strings.Contains(name, mark) {
			switch path.Ext(name) {
			case ".ts", ".tsx", ".js", ".jsx", ".mjs", ".cjs":
				return true
			}
		}
	}
	return false
}

// hasAutomaticQuickCheck says whether Atrui can work out a narrow check by
// itself for this kind of project: Go modules, and Rust workspaces.
func hasAutomaticQuickCheck(dir string) bool {
	return exists(filepath.Join(dir, "go.mod")) || (isRustWorkspace(dir) && !testsCannotRunHere(dir))
}
