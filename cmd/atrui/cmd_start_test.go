package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// accountProject is a git project whose roster lists only API accounts (taken
// from accountSwarmRoster: 1 + 1 + 1 request slots) and whose board is empty,
// so `atrui start --once` finishes at once and sends no requests.
func accountProject(t *testing.T) string {
	t.Helper()
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_SYSTEM", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")

	dir := initProject(t)
	must(t, os.WriteFile(filepath.Join(dir, "swarm", "seats.yaml"), []byte(accountSwarmRoster), 0o644))
	must(t, os.WriteFile(filepath.Join(dir, "swarm", "TASKS.jsonl"), nil, 0o644))

	git(t, dir, "init", "-q", "-b", "main")
	git(t, dir, "config", "user.email", "test@example.com")
	git(t, dir, "config", "user.name", "Test")
	git(t, dir, "add", ".gitignore", "swarm/seats.yaml", "swarm/TASKS.jsonl")
	git(t, dir, "commit", "-q", "-m", "chore: initial commit")
	return dir
}

// forgetEnv makes sure a variable is unset for this test and put back after.
func forgetEnv(t *testing.T, names ...string) {
	t.Helper()
	for _, name := range names {
		t.Setenv(name, "") // registers the restore
		os.Unsetenv(name)
	}
}

var accountKeys = []string{"VIBE_API_KEY", "AGENTRUN_API_KEY_1", "AGENTRUN_API_KEY_2"}

func TestStartRefusesToRunWhenAnAccountKeyIsMissing(t *testing.T) {
	dir := accountProject(t)
	forgetEnv(t, accountKeys...)

	code, _, stderr := runCLI(t, "start", "--dir", dir, "--once", "--addr", "127.0.0.1:0")
	if code == 0 {
		t.Fatal("start should refuse to run without the API keys")
	}
	for _, name := range accountKeys {
		if !strings.Contains(stderr, name) {
			t.Errorf("the message should name %s, so it can be fixed in one go:\n%s", name, stderr)
		}
	}
}

func TestStartReadsKeysFromTheDotEnvFileAndSizesWorkersFromTheRoster(t *testing.T) {
	dir := accountProject(t)
	forgetEnv(t, accountKeys...)
	env := "VIBE_API_KEY=key-vibe\nAGENTRUN_API_KEY_1=key-1\nAGENTRUN_API_KEY_2=key-2\n"
	must(t, os.WriteFile(filepath.Join(dir, ".env"), []byte(env), 0o600))

	code, stdout, stderr := runCLI(t, "start", "--dir", dir, "--once", "--addr", "127.0.0.1:0")
	if code != 0 {
		t.Fatalf("start failed (%d): %s", code, stderr)
	}
	if !strings.Contains(stdout, "3 API accounts") || !strings.Contains(stdout, "workers: 3") {
		t.Errorf("want 3 accounts and one worker per request slot (3), got:\n%s", stdout)
	}
}

func TestStartLetsAPersonChooseTheNumberOfWorkers(t *testing.T) {
	dir := accountProject(t)
	t.Setenv("VIBE_API_KEY", "key-vibe")
	t.Setenv("AGENTRUN_API_KEY_1", "key-1")
	t.Setenv("AGENTRUN_API_KEY_2", "key-2")

	_, stdout, _ := runCLI(t, "start", "--dir", dir, "--once", "--workers", "1", "--addr", "127.0.0.1:0")
	if !strings.Contains(stdout, "workers: 1") {
		t.Errorf("--workers 1 was not respected:\n%s", stdout)
	}
	if code, _, _ := runCLI(t, "start", "--dir", dir, "--workers", "-3"); code != 2 {
		t.Errorf("a negative --workers should be a usage error (exit 2), got %d", code)
	}
}

func TestStartLimitsParallelTestsToFourByDefaultAndAcceptsAnotherNumber(t *testing.T) {
	dir := accountProject(t)
	t.Setenv("AGENTRUN_API_KEY_1", "k1")
	t.Setenv("AGENTRUN_API_KEY_2", "k2")
	t.Setenv("VIBE_API_KEY", "k0")

	_, stdout, _ := runCLI(t, "start", "--dir", dir, "--once", "--addr", "127.0.0.1:0")
	if !strings.Contains(stdout, "tests at once: 4") {
		t.Errorf("the default should be 4 tests at once:\n%s", stdout)
	}
	_, stdout, _ = runCLI(t, "start", "--dir", dir, "--once", "--max-concurrent-tests", "2", "--addr", "127.0.0.1:0")
	if !strings.Contains(stdout, "tests at once: 2") {
		t.Errorf("--max-concurrent-tests 2 was not respected:\n%s", stdout)
	}
	if code, _, _ := runCLI(t, "start", "--dir", dir, "--max-concurrent-tests", "0"); code != 2 {
		t.Errorf("zero tests at once would block everything; want a usage error (exit 2), got %d", code)
	}
}
