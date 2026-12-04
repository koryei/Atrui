package main

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/koryei/atrui/internal/connect"
)

func withValidator(t *testing.T, check func(kind connect.Kind, key string) error) {
	t.Helper()
	old := validateKey
	validateKey = func(_ context.Context, kind connect.Kind, _, key string) error { return check(kind, key) }
	t.Cleanup(func() { validateKey = old })
}

func writeDotEnv(t *testing.T, dir, text string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, ".env"), []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
}

// A fresh project whose .env already holds working keys needs no questions.
func TestKeysAlreadyInDotEnvConnectWithoutAnyQuestion(t *testing.T) {
	dir := t.TempDir()
	writeDotEnv(t, dir, "AGENTRUN_KEY_1=ar_live_a\nAGENTRUN_KEY_2=ar_live_b\n")
	withValidator(t, func(connect.Kind, string) error { return nil })

	var out bytes.Buffer
	n := autoConnect(context.Background(), dir, &out)

	if n != 1 || !connect.Configured(dir) {
		t.Fatalf("connected %d providers, configured = %v\n%s", n, connect.Configured(dir), out.String())
	}
	if !strings.Contains(out.String(), "✓ AgentRun Cloud: 2 keys found in .env") {
		t.Errorf("the person is not told what happened:\n%s", out.String())
	}
}

func TestAKeyTheProviderRefusesIsLeftOutAndExplained(t *testing.T) {
	dir := t.TempDir()
	writeDotEnv(t, dir, "OPENAI_API_KEY=sk-bad\nDEEPSEEK_API_KEY=ds-good\n")
	withValidator(t, func(kind connect.Kind, key string) error {
		if key == "sk-bad" {
			return errors.New("OpenAI did not accept this key. Check it at platform.openai.com.")
		}
		return nil
	})

	var out bytes.Buffer
	n := autoConnect(context.Background(), dir, &out)

	if n != 1 {
		t.Fatalf("connected %d providers, want only the good one\n%s", n, out.String())
	}
	if !strings.Contains(out.String(), "✗ OpenAI API key: OPENAI_API_KEY was not accepted") {
		t.Errorf("the refused key is not explained:\n%s", out.String())
	}
}

// With no network the key cannot be checked; it is kept so the person can
// still start and see the real error where it belongs.
func TestAnUnreachableProviderDoesNotBlockStartingUp(t *testing.T) {
	dir := t.TempDir()
	writeDotEnv(t, dir, "OPENAI_API_KEY=sk-test\n")
	withValidator(t, func(connect.Kind, string) error { return connect.ErrUnreachable })

	if n := autoConnect(context.Background(), dir, &bytes.Buffer{}); n != 1 {
		t.Errorf("connected %d, want 1", n)
	}
}

func TestNoKeysMeansTheGuidedSetupTakesOver(t *testing.T) {
	if n := autoConnect(context.Background(), t.TempDir(), &bytes.Buffer{}); n != 0 {
		t.Errorf("connected %d from an empty folder", n)
	}
}

// A project set up by the guide has no `atrui init` behind it, so the first
// start must keep Atrui's run-time folder out of git by itself.
func TestStartingAFreshProjectKeepsRuntimeStateOutOfGit(t *testing.T) {
	dir := t.TempDir()
	if err := ensureBoard(dir); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(dir, ".gitignore"))
	if err != nil || !strings.Contains(string(data), stateDirName+"/") {
		t.Errorf(".gitignore = %q, %v", data, err)
	}
	if _, err := os.Stat(filepath.Join(dir, swarmDirName, "TASKS.jsonl")); err != nil {
		t.Errorf("no task list was made: %v", err)
	}
}
