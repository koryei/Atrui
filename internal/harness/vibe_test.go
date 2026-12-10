package harness

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestVibeIsLaunchedWithIsolatedHomeAndSafeFlags(t *testing.T) {
	dump := filepath.Join(t.TempDir(), "dump")
	t.Setenv("DUMP_FILE", dump)
	bin := fakeCLI(t, `{ for a in "$@"; do echo "ARG:$a"; done; echo "HOME:$VIBE_HOME"; echo "PWD:$(pwd -P)"; } > "$DUMP_FILE"`)

	req := validRequest(t, AgentVibe)
	req.Model, req.Reasoning = "mistral-large-latest", "high"
	req.Limits = Limits{MaxTurns: 7, MaxCostUSD: 1.5}
	req.Timeout = 90 * time.Second
	result, err := run(t, vibeAdapter{bin: bin}, req)
	if err != nil || !result.Success {
		t.Fatalf("result %+v, err %v", result, err)
	}

	data, _ := os.ReadFile(dump)
	lines := strings.Split(strings.TrimSpace(string(data)), "\n")
	args := lines[:len(lines)-2]
	for i := range args {
		args[i] = strings.TrimPrefix(args[i], "ARG:")
	}
	if !slices.Equal(args[:1], []string{"--prompt-file"}) {
		t.Errorf("args = %v, want a prompt file first", args)
	}
	for _, flag := range [][2]string{
		{"--output", "text"}, {"--trust", ""}, {"--auto-approve", ""},
		{"--model", "mistral-large-latest"}, {"--thinking", "high"},
		{"--max-turns", "7"}, {"--max-price", "1.50"}, {"--time-limit", "90"},
	} {
		i := slices.Index(args, flag[0])
		if i < 0 || (flag[1] != "" && (i+1 >= len(args) || args[i+1] != flag[1])) {
			t.Errorf("%s %s missing from %v", flag[0], flag[1], args)
		}
	}
	if got := lines[len(lines)-2]; got != "HOME:"+req.SeatHome {
		t.Errorf("%s, want HOME:%s", got, req.SeatHome)
	}
	if realWorkDir, _ := filepath.EvalSymlinks(req.WorkDir); lines[len(lines)-1] != "PWD:"+realWorkDir {
		t.Errorf("vibe ran in %q, want %q", lines[len(lines)-1], realWorkDir)
	}
	// The prompt itself arrived through the file, exactly as given.
	promptFile := args[slices.Index(args, "--prompt-file")+1]
	if data, err := os.ReadFile(promptFile); err == nil {
		t.Errorf("the prompt file %s was left behind: %q", promptFile, data)
	}
}

// A prompt is a person's own words: it may start with a dash or hold anything
// a shell would choke on. Through a file it reaches Vibe unchanged.
func TestVibePromptIsPassedThroughAFile(t *testing.T) {
	dump := filepath.Join(t.TempDir(), "dump")
	t.Setenv("DUMP_FILE", dump)
	bin := fakeCLI(t, `cat "$2" > "$DUMP_FILE"`)

	req := validRequest(t, AgentVibe)
	req.Prompt = "--skip-every-check && add $(a test) \"for\" the uploader"
	if result, err := run(t, vibeAdapter{bin: bin}, req); err != nil || !result.Success {
		t.Fatalf("result %+v, err %v", result, err)
	}
	if got, _ := os.ReadFile(dump); string(got) != req.Prompt {
		t.Errorf("vibe was given %q, want %q", got, req.Prompt)
	}
}

func TestVibeOptionalFlagsAreOmittedWhenUnset(t *testing.T) {
	inv := buildVibeInvocation("vibe", Request{Prompt: "p", WorkDir: "/w", SeatHome: "/h"}, "/tmp/p")
	for _, flag := range []string{"--model", "--thinking", "--max-turns", "--max-price", "--time-limit"} {
		if slices.Contains(inv.Args, flag) {
			t.Errorf("unexpected flag %q in %v", flag, inv.Args)
		}
	}
}

func TestVibeNeedsALoginFolder(t *testing.T) {
	req := validRequest(t, AgentVibe)
	req.SeatHome = filepath.Join(t.TempDir(), "never-logged-in")
	_, err := run(t, vibeAdapter{bin: "vibe"}, req)
	if err == nil || !strings.Contains(err.Error(), "vibe --setup") {
		t.Errorf("err = %v, want advice to run vibe --setup", err)
	}
}
