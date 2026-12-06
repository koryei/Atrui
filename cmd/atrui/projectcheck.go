package main

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// projectCheck is the command that proves a task works, found from what the
// project is made of. Every task planned from a goal must pass it before its
// work is merged, which is what "Tests passed" in the feed means. It returns
// "" when the project has no tests Atrui knows how to run; tasks then merge
// without a check, and the feed does not claim they were tested.
func projectCheck(dir string) string {
	if custom := customCheck(dir); custom != "" {
		return custom
	}
	return detectedCheck(dir)
}

// testCmdFile holds a person's own test command for a project, one line, in
// the project's .atrui folder. It wins over what Atrui works out by itself, for
// projects whose full test run cannot pass on this computer (a test that needs
// a screen or a browser, say) or is far too slow to run for every task.
const testCmdFile = "test-cmd"

// customCheck reads the person's own test command, or "" when there is none.
func customCheck(dir string) string {
	data, err := os.ReadFile(filepath.Join(dir, stateDirName, testCmdFile))
	if err != nil {
		return ""
	}
	line, _, _ := strings.Cut(strings.TrimSpace(string(data)), "\n")
	return strings.TrimSpace(line)
}

// detectedCheck is the test command worked out from the project's own files.
func detectedCheck(dir string) string {
	switch {
	case exists(filepath.Join(dir, "go.mod")):
		return "go vet ./... && go test ./..."
	case hasNpmTest(filepath.Join(dir, "package.json")):
		return nodeTestCommand(nodeManager(dir))
	case isRustProject(dir):
		return rustCheck(dir)
	}
	return ""
}

// buildCheck is the quicker command that proves the project still holds
// together, used when its own tests already fail and a person chooses to carry
// on with a build check for one goal. It returns "" when Atrui cannot work one
// out, and the choice is then not offered at all.
//
// It starts from the build command the QA step already uses, so the two can
// never disagree about how a project is built, and adds the one case QA does
// not need: a TypeScript project with no build script still has a type check.
func buildCheck(dir string) string {
	if command := projectBuild(dir); command != "" {
		return command
	}
	if exists(filepath.Join(dir, "tsconfig.json")) {
		return "npx tsc --noEmit"
	}
	return ""
}

// nodeManager is the package manager a JavaScript project uses, told by which
// lockfile it keeps. A project with none is treated as an npm project.
func nodeManager(dir string) string {
	switch {
	case exists(filepath.Join(dir, "pnpm-lock.yaml")):
		return "pnpm"
	case exists(filepath.Join(dir, "yarn.lock")):
		return "yarn"
	}
	return "npm"
}

// nodeTestCommand runs a JavaScript project's tests with its own manager, so a
// pnpm project is not asked to find npm-only things (and the reverse).
func nodeTestCommand(manager string) string {
	if manager == "npm" {
		return "npm test --silent"
	}
	return manager + " test"
}

// projectSetup is the command that makes a fresh checkout of the project able
// to run its tests. A new git worktree contains only tracked files, so a
// JavaScript project has no node_modules there and every test would fail
// with "not found". It returns "" for projects whose tests need no setup.
// Lockfiles are respected (frozen): setup must never rewrite them.
func projectSetup(dir string) string {
	if detectedCheck(dir) != nodeTestCommand(nodeManager(dir)) {
		return ""
	}
	switch nodeManager(dir) {
	case "pnpm":
		return "pnpm install --frozen-lockfile --prefer-offline"
	case "yarn":
		return "yarn install --frozen-lockfile"
	}
	if exists(filepath.Join(dir, "package-lock.json")) {
		return "npm ci --prefer-offline --no-audit --no-fund"
	}
	return "npm install --no-audit --no-fund"
}

// projectTools lists the programs that must be installed on this computer for
// the project's check (and its setup) to run at all.
func projectTools(dir string) []string {
	switch check := detectedCheck(dir); {
	case check == "":
		return nil
	case strings.HasPrefix(check, "go "):
		return []string{"go"}
	case strings.HasPrefix(check, "cargo "):
		return []string{"cargo"}
	}
	return []string{"node", nodeManager(dir)}
}

// lookPath finds a program on PATH. It is a variable so tests can pretend
// programs are (not) installed.
var lookPath = exec.LookPath

// checkProjectTools stops a goal before anything is paid for when this
// computer cannot run the project's tests. Every task has to pass them before
// it is merged, so without these programs each task would run, cost money,
// and then be thrown away.
func checkProjectTools(dir string) error {
	var missing []string
	for _, tool := range projectTools(dir) {
		if _, err := lookPath(tool); err != nil {
			missing = append(missing, tool)
		}
	}
	if len(missing) == 0 {
		return nil
	}
	return fmt.Errorf("this computer cannot test the project yet: %s %s not installed. %s Then send the goal again",
		strings.Join(missing, " and "), isOrAre(len(missing)), installHint(missing))
}

func isOrAre(n int) string {
	if n == 1 {
		return "is"
	}
	return "are"
}

// installHint names a way to install what is missing, in plain words.
func installHint(missing []string) string {
	for _, tool := range missing {
		switch tool {
		case "node", "npm", "pnpm", "yarn":
			return "Install Node.js and your package manager (for example `brew install node pnpm`, or see nodejs.org), then run the install step once in the project (`pnpm install` or `npm install`)."
		case "go":
			return "Install Go from go.dev/dl."
		case "cargo":
			return "Install Rust from rustup.rs."
		}
	}
	return "Install them first."
}

func exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

// hasNpmTest is true when package.json defines a real test script (not the
// placeholder that `npm init` writes, which always fails).
func hasNpmTest(path string) bool {
	data, err := os.ReadFile(path)
	if err != nil {
		return false
	}
	var pkg struct {
		Scripts map[string]string `json:"scripts"`
	}
	if json.Unmarshal(data, &pkg) != nil {
		return false
	}
	script := strings.TrimSpace(pkg.Scripts["test"])
	return script != "" && !strings.Contains(script, "no test specified")
}
