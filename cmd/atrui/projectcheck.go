package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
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
//
// The file is a command, so where it came from matters: a project cloned from
// somewhere can carry its own .atrui/test-cmd, and running that would let a
// repository run a program of its choosing on this computer. See
// trustedProjectCommand for the rule that decides.
const testCmdFile = "test-cmd"

// customCheck reads the person's own test command, or "" when there is none.
func customCheck(dir string) string {
	command, _ := trustedProjectCommand(dir, testCmdFile)
	return command
}

// customCheckRefusal says, in one sentence, why a project's own test command was
// not used, or "" when nothing was refused. It is shown when a goal starts, so
// a person whose command came with the repository is told why Atrui is using its
// own instead of being left to wonder.
func customCheckRefusal(dir string) string {
	_, refused := trustedProjectCommand(dir, testCmdFile)
	return refused
}

// trustedProjectCommand reads a one-line command a person saved in the project's
// .atrui folder, but only when the person is the source of it. A file that git
// tracks came with the code: it is used only when this person approved exactly
// that command for this project, which is remembered in Atrui's own settings
// folder as the command's hash. Anything else is refused, with a sentence saying
// so, and Atrui falls back to the check it works out for itself.
func trustedProjectCommand(dir, name string) (command, refused string) {
	path := filepath.Join(dir, stateDirName, name)
	command = readOneLine(path)
	if command == "" {
		return "", ""
	}
	if !gitTracks(dir, path) {
		return command, "" // made here, by the person or by Atrui for them
	}
	if commandApproved(dir, command) {
		return command, ""
	}
	return "", fmt.Sprintf("The %s/%s that came with this repository was not run, because it names a command of its own. Save the command again in this project to approve it.", stateDirName, name)
}

// gitTracks reports whether git would put path back when the repository is
// cloned, which is exactly what tells a file that came with the code apart from
// one this person made on this computer.
func gitTracks(dir, path string) bool {
	rel, err := filepath.Rel(dir, path)
	if err != nil {
		return false
	}
	cmd := exec.Command("git", "-C", dir, "ls-files", "--error-unmatch", "--", rel)
	// The answer is only the exit code, and nothing outside git needs to be
	// inherited to ask the question.
	cmd.Env = scrubbedEnv()
	cmd.Stdout, cmd.Stderr = io.Discard, io.Discard
	return cmd.Run() == nil
}

// approvedChecksPath is where Atrui remembers which project commands the person
// approved. It sits in Atrui's own folder, never in a project, so a repository
// can never bring its own approval along with a command it ships.
func approvedChecksPath() string {
	home, err := atruiHome()
	if err != nil {
		return ""
	}
	return filepath.Join(home, "approved-checks.json")
}

// approvedChecks is the remembered answer to "did this person approve this
// command for this project?", as a hash per project. Only the hash is kept, so
// the file cannot be used to read a command back out.
type approvedChecks struct {
	Projects map[string]string `json:"projects"`
}

// commandHash is how an approved command is remembered.
func commandHash(command string) string {
	sum := sha256.Sum256([]byte(strings.TrimSpace(command)))
	return hex.EncodeToString(sum[:])
}

// projectKey is a project's own path with symlinks resolved, so the same project
// is never remembered under two names.
func projectKey(dir string) string {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return ""
	}
	if real, err := filepath.EvalSymlinks(abs); err == nil {
		return real
	}
	return abs
}

// commandApproved reports whether this person approved this exact command for
// this project.
func commandApproved(dir, command string) bool {
	path, key := approvedChecksPath(), projectKey(dir)
	if path == "" || key == "" {
		return false
	}
	checks, err := readApprovedChecks(path)
	if err != nil {
		return false
	}
	return checks.Projects[key] == commandHash(command)
}

// approveProjectCommand remembers that the person chose this command for this
// project. It is called when Atrui itself saves a command the person asked for,
// which is the moment they approved it.
func approveProjectCommand(dir, command string) error {
	path, key := approvedChecksPath(), projectKey(dir)
	if command == "" || path == "" || key == "" {
		return nil
	}
	checks, err := readApprovedChecks(path)
	if err != nil {
		return fmt.Errorf("read %s: %w", path, err)
	}
	if checks.Projects == nil {
		checks.Projects = map[string]string{}
	}
	checks.Projects[key] = commandHash(command)
	data, err := json.MarshalIndent(checks, "", "  ")
	if err != nil {
		return err
	}
	// The file is written beside where it belongs and renamed, so a crash never
	// leaves half an approvals list. It and its folder are for this person's
	// eyes only, like the rest of Atrui's settings.
	folder := filepath.Dir(path)
	if err := os.MkdirAll(folder, 0o700); err != nil {
		return err
	}
	if err := os.Chmod(folder, 0o700); err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, append(data, '\n'), 0o600); err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		os.Remove(tmp)
		return err
	}
	return nil
}

// readApprovedChecks reads the approvals file. A missing file is no approvals,
// and a damaged one is treated the same way: the cost is one command that has to
// be approved again, never a program that refuses to run.
func readApprovedChecks(path string) (approvedChecks, error) {
	var checks approvedChecks
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return checks, nil
	}
	if err != nil {
		return checks, err
	}
	if err := json.Unmarshal(data, &checks); err != nil {
		return approvedChecks{}, nil
	}
	return checks, nil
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
