package main

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// writeRoster replaces the project's roster with two seats whose login folders
// live inside the test's own temporary folder.
func writeRoster(t *testing.T, dir string) (codexHome, claudeHome string) {
	t.Helper()
	codexHome = filepath.Join(dir, "homes", "dev-01")
	claudeHome = filepath.Join(dir, "homes", "orch-01")
	roster := "seats:\n" +
		"  - { id: dev-01, role: dev, provider: codex, home: \"" + codexHome + "\" }\n" +
		"  - { id: orch-01, role: orchestrator, provider: claude, home: \"" + claudeHome + "\" }\n"
	if err := os.WriteFile(filepath.Join(dir, "swarm", "seats.yaml"), []byte(roster), 0o644); err != nil {
		t.Fatal(err)
	}
	return codexHome, claudeHome
}

// fakeProgram puts a stand-in sign-in program first on PATH. It records the
// arguments and the login folder it was given instead of contacting anyone.
func fakeProgram(t *testing.T, name, record string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("the stand-in programs are shell scripts")
	}
	bin := t.TempDir()
	script := "#!/bin/sh\necho \"$@ | $CODEX_HOME | $CLAUDE_CONFIG_DIR\" > \"" + record + "\"\n"
	if err := os.WriteFile(filepath.Join(bin, name), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
}

func TestSeatsLoginCreatesPrivateFolderAndRunsCodexLogin(t *testing.T) {
	dir := initProject(t)
	codexHome, _ := writeRoster(t, dir)
	record := filepath.Join(t.TempDir(), "record")
	fakeProgram(t, "codex", record)

	code, stdout, stderr := runCLI(t, "seats", "login", "--dir", dir, "dev-01")
	if code != 0 {
		t.Fatalf("code %d: %s", code, stderr)
	}
	if !strings.Contains(stdout, "dev-01 is signed in") {
		t.Errorf("output = %q", stdout)
	}

	info, err := os.Stat(codexHome)
	if err != nil {
		t.Fatalf("login folder was not created: %v", err)
	}
	if runtime.GOOS != "windows" && info.Mode().Perm() != 0o700 {
		t.Errorf("login folder mode = %v, want 0700 (it will hold a token)", info.Mode().Perm())
	}
	got, _ := os.ReadFile(record)
	if want := "login | " + codexHome + " | "; !strings.HasPrefix(string(got), want) {
		t.Errorf("codex was run as %q, want it to start with %q", got, want)
	}
}

func TestSeatsLoginUsesClaudeAuthLoginForClaudeSeats(t *testing.T) {
	dir := initProject(t)
	_, claudeHome := writeRoster(t, dir)
	record := filepath.Join(t.TempDir(), "record")
	fakeProgram(t, "claude", record)

	if code, _, stderr := runCLI(t, "seats", "login", "--dir", dir, "orch-01"); code != 0 {
		t.Fatalf("code %d: %s", code, stderr)
	}
	got, _ := os.ReadFile(record)
	if !strings.HasPrefix(string(got), "auth login | ") || !strings.Contains(string(got), "| "+claudeHome) {
		t.Errorf("claude was run as %q", got)
	}
}

func TestSeatsLoginExplainsMistakes(t *testing.T) {
	dir := initProject(t)
	writeRoster(t, dir)
	t.Setenv("PATH", t.TempDir()) // neither codex nor claude can be found

	code, _, stderr := runCLI(t, "seats", "login", "--dir", dir, "nope")
	if code != 1 || !strings.Contains(stderr, `no seat named "nope"`) || !strings.Contains(stderr, "dev-01") {
		t.Errorf("unknown seat: code %d, stderr %q", code, stderr)
	}

	code, _, stderr = runCLI(t, "seats", "login", "--dir", dir, "dev-01")
	if code != 1 || !strings.Contains(stderr, "not installed") {
		t.Errorf("missing program: code %d, stderr %q", code, stderr)
	}

	if code, _, _ := runCLI(t, "seats", "login", "--dir", dir); code != 2 {
		t.Errorf("no seat id: code %d, want 2 (usage mistake)", code)
	}
}
