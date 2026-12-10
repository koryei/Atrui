package harness

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func newTestToolbox(t *testing.T) (*toolbox, string) {
	t.Helper()
	dir := t.TempDir()
	return newToolbox(dir, []string{"src/", "notes.txt"}, "echo checking"), dir
}

func TestToolsRefuseEveryWayOutOfTheProject(t *testing.T) {
	box, dir := newTestToolbox(t)
	outside := t.TempDir()
	must(t, os.WriteFile(filepath.Join(outside, "secret.txt"), []byte("top secret"), 0o644))
	must(t, os.WriteFile(filepath.Join(dir, ".env"), []byte("KEY=1"), 0o644))
	must(t, os.MkdirAll(filepath.Join(dir, ".git"), 0o755))

	paths := []string{"../secret.txt", "src/../../secret.txt", "/etc/passwd", ".git/config", ".env", "src/.env.local", "..", "a\x00b"}
	for _, p := range paths {
		for _, tool := range []string{"read_file", "list_files", "write_file"} {
			out := box.call(context.Background(), tool, `{"path":`+quote(p)+`,"content":"x"}`)
			if !strings.HasPrefix(out, toolErrorPrefix) {
				t.Errorf("%s %q was allowed: %q", tool, p, out)
			}
		}
	}
	if runtime.GOOS != "windows" {
		// A link inside the project that points outside it must not be followed.
		must(t, os.Symlink(outside, filepath.Join(dir, "src")))
		if out := box.call(context.Background(), "read_file", `{"path":"src/secret.txt"}`); !strings.Contains(out, "outside the project") {
			t.Errorf("symlink escape on read: %q", out)
		}
		if out := box.call(context.Background(), "write_file", `{"path":"src/new.txt","content":"x"}`); !strings.HasPrefix(out, toolErrorPrefix) {
			t.Errorf("symlink escape on write: %q", out)
		}
		if _, err := os.Stat(filepath.Join(outside, "new.txt")); err == nil {
			t.Error("a file was written outside the project through a link")
		}
	}
}

func quote(s string) string {
	out := strings.NewReplacer(`\`, `\\`, `"`, `\"`, "\x00", `\u0000`).Replace(s)
	return `"` + out + `"`
}

func TestWritesAreLimitedToTheFileScope(t *testing.T) {
	box, dir := newTestToolbox(t)
	ctx := context.Background()

	for _, ok := range []string{"src/a.go", "src/deep/er/b.go", "notes.txt"} {
		if out := box.call(ctx, "write_file", `{"path":"`+ok+`","content":"hi"}`); strings.HasPrefix(out, toolErrorPrefix) {
			t.Errorf("%s should be allowed: %s", ok, out)
		}
	}
	// "src2" shares a prefix with "src/" but is a different folder.
	for _, no := range []string{"main.go", "src2/a.go", "notes.txt.bak", "./other/x.go"} {
		if out := box.call(ctx, "write_file", `{"path":"`+no+`","content":"hi"}`); !strings.Contains(out, "outside the files you may change") {
			t.Errorf("%s should be refused: %s", no, out)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, "src2")); err == nil {
		t.Error("a refused write still created a folder")
	}
}

func TestAppendBuildsLongFilesInPieces(t *testing.T) {
	box, dir := newTestToolbox(t)
	ctx := context.Background()
	box.call(ctx, "write_file", `{"path":"notes.txt","content":"one\n"}`)
	box.call(ctx, "write_file", `{"path":"notes.txt","content":"two\n","append":true}`)
	if data, _ := os.ReadFile(filepath.Join(dir, "notes.txt")); string(data) != "one\ntwo\n" {
		t.Errorf("notes.txt = %q", data)
	}
	box.call(ctx, "write_file", `{"path":"notes.txt","content":"fresh\n"}`)
	if data, _ := os.ReadFile(filepath.Join(dir, "notes.txt")); string(data) != "fresh\n" {
		t.Errorf("without append the file is replaced; got %q", data)
	}
}

func TestReadingAndListingStayShort(t *testing.T) {
	box, dir := newTestToolbox(t)
	ctx := context.Background()
	bigSize := maxReadBytes + 1000
	must(t, os.WriteFile(filepath.Join(dir, "big.txt"), []byte(strings.Repeat("x", bigSize)), 0o644))
	for i := 0; i < maxListEntries+20; i++ {
		must(t, os.WriteFile(filepath.Join(dir, fmt.Sprintf("f%04d", i)), nil, 0o644))
	}

	read := box.call(ctx, "read_file", `{"path":"big.txt"}`)
	wantOffset := fmt.Sprintf("offset=%d", maxReadBytes)
	if len(read) > maxReadBytes+200 || !strings.Contains(read, wantOffset) {
		t.Errorf("read returned %d bytes: ...%q", len(read), read[len(read)-80:])
	}
	if next := box.call(ctx, "read_file", fmt.Sprintf(`{"path":"big.txt","offset":%d}`, bigSize-10)); len(next) != 10 {
		t.Errorf("the tail read returned %d bytes", len(next))
	}
	list := box.call(ctx, "list_files", `{}`)
	if lines := strings.Count(list, "\n") + 1; lines != maxListEntries+1 || !strings.Contains(list, "more") {
		t.Errorf("list has %d lines", lines)
	}
	if strings.Contains(list, ".git") {
		t.Error("the listing should hide .git")
	}
}

func TestRunCheckReportsPassAndFailure(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses sh")
	}
	box, _ := newTestToolbox(t)
	ctx := context.Background()

	if out := box.call(ctx, "run_check", ``); !strings.Contains(out, "check passed") || !strings.Contains(out, "checking") {
		t.Errorf("passing check: %q", out)
	}
	box.check = "echo broken >&2; exit 3"
	if out := box.call(ctx, "run_check", `{}`); !strings.Contains(out, "FAILED (exit 3)") || !strings.Contains(out, "broken") {
		t.Errorf("failing check: %q", out)
	}
	box.check = ""
	if out := box.call(ctx, "run_check", `{}`); !strings.HasPrefix(out, toolErrorPrefix) {
		t.Errorf("no check configured: %q", out)
	}
	for _, spec := range box.specs() {
		if spec.Function.Name == "run_check" {
			t.Error("run_check should not be offered when there is no check command")
		}
	}
}

func TestBadToolCallsBecomeTextTheModelCanReadNotCrashes(t *testing.T) {
	box, _ := newTestToolbox(t)
	for _, c := range [][2]string{{"delete_everything", `{}`}, {"read_file", `{not json`}, {"read_file", `{"path":"missing.txt"}`}} {
		if out := box.call(context.Background(), c[0], c[1]); !strings.HasPrefix(out, toolErrorPrefix) {
			t.Errorf("%s(%s) = %q", c[0], c[1], out)
		}
	}
}

func TestSpecSummaryKeepsHeadingsAndFirstLinesOnly(t *testing.T) {
	dir := t.TempDir()
	if got := specSummary(dir, 1000); got != "" {
		t.Errorf("no SPEC.md should give an empty summary, got %q", got)
	}
	must(t, os.WriteFile(filepath.Join(dir, "SPEC.md"), []byte("# Title\n\nThe point.\nSecond line.\n\n## Part\nPart intro.\nPart detail.\n"), 0o644))
	if got := specSummary(dir, 1000); got != "# Title\nThe point.\n## Part\nPart intro." {
		t.Errorf("summary = %q", got)
	}
	if got := specSummary(dir, 20); len(got) > 20 || !strings.HasPrefix(got, "# Title") {
		t.Errorf("a tiny budget gave %q", got)
	}
	must(t, os.WriteFile(filepath.Join(dir, "SPEC.md"), []byte("just\nplain\nlines\n"), 0o644))
	if got := specSummary(dir, 1000); got != "just\nplain\nlines" {
		t.Errorf("unstructured spec gave %q", got)
	}
}

func TestCheckFitsNeverRewritesMessages(t *testing.T) {
	big := strings.Repeat("y", 3000)
	msgs := []chatMessage{
		{Role: "system", Content: text("sys")},
		{Role: "user", Content: text("task")},
		{Role: "assistant", ToolCalls: []toolCall{{ID: "1"}}},
		{Role: "tool", ToolCallID: "1", Content: text(big)},
	}
	if err := checkFits(msgs, 0, conversationTokens(msgs, 0)); err != nil {
		t.Fatalf("a conversation exactly at the limit was refused: %v", err)
	}
	err := checkFits(msgs, 0, 10)
	if !errors.Is(err, errContextFull) {
		t.Fatalf("err = %v, want errContextFull", err)
	}
	if *msgs[3].Content != big {
		t.Error("checkFits changed a message")
	}
}

func TestOversizedTicketIsRefusedInsteadOfCut(t *testing.T) {
	_, err := buildGatewayMessages(Request{Prompt: strings.Repeat("word ", 9000), WorkDir: t.TempDir()}, 300, Limits{MaxContextTokens: 8000, MaxCompletionTokens: 1500})
	if err == nil || !strings.Contains(err.Error(), "too long") {
		t.Errorf("err = %v", err)
	}
}

func TestRunCheckScrubsSecretsFromSubprocessEnv(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses sh")
	}
	t.Setenv("AGENTRUN_KEY_1", "secret-ar")
	t.Setenv("RELAY_KEY", "secret-relay")
	t.Setenv("ATRUI_LOG_WEBHOOK_URL", "https://discord.com/api/webhooks/1/secret")
	t.Setenv("OPENAI_API_KEY", "sk-secret")
	t.Setenv("SAFE_TEST_VAR", "ok")

	// The check prints only the names this test asks about. `env` on its own
	// would dump the whole machine environment, and run_check keeps just the
	// last maxCheckOutput bytes of a check's output: on a runner with a large
	// environment the variable under test can fall outside what the test can
	// then see, which says nothing about whether the child received it.
	check := `echo "SAFE_TEST_VAR=$SAFE_TEST_VAR"; ` +
		`echo "AGENTRUN_KEY_1=$AGENTRUN_KEY_1"; ` +
		`echo "RELAY_KEY=$RELAY_KEY"; ` +
		`echo "ATRUI_LOG_WEBHOOK_URL=$ATRUI_LOG_WEBHOOK_URL"; ` +
		`echo "OPENAI_API_KEY=$OPENAI_API_KEY"`
	box := newToolbox(t.TempDir(), []string{"a.txt"}, check)
	out := box.call(context.Background(), "run_check", `{}`)
	// A scrubbed name is absent from the child's environment, so it expands to
	// nothing: no value of a secret may appear in what the check printed.
	for _, secret := range []string{"secret-ar", "secret-relay", "sk-secret", "discord.com/api/webhooks"} {
		if strings.Contains(out, secret) {
			t.Errorf("run_check leaked %q: %s", secret, out)
		}
	}
	if !strings.Contains(out, "SAFE_TEST_VAR=ok") {
		t.Errorf("run_check dropped non-secret var: %s", out)
	}
}

func TestToolsBlockDanglingSymlinkCaseEnvAtruiAndSecretReads(t *testing.T) {
	box, dir := newTestToolbox(t)
	outside := t.TempDir()
	must(t, os.MkdirAll(filepath.Join(dir, ".atrui"), 0o755))
	must(t, os.MkdirAll(filepath.Join(dir, "src"), 0o755))
	must(t, os.WriteFile(filepath.Join(dir, ".atrui", "passcode"), []byte("123456"), 0o600))
	must(t, os.WriteFile(filepath.Join(dir, ".ENV"), []byte("KEY=1"), 0o644))
	must(t, os.WriteFile(filepath.Join(dir, "server.pem"), []byte("SECRET"), 0o644))
	must(t, os.WriteFile(filepath.Join(dir, "src", "fixture.go"), []byte("const k = \"sk-abcdefghijklmnopqrstuvwxyz1234\""), 0o644))

	for _, p := range []string{".ENV", "src/.ENV.local", ".atrui/passcode", ".ATRUI/passcode", "server.pem"} {
		if out := box.call(context.Background(), "read_file", `{"path":`+quote(p)+`}`); !strings.HasPrefix(out, toolErrorPrefix) {
			t.Errorf("read_file(%q) was allowed: %q", p, out)
		}
	}
	if list := box.call(context.Background(), "list_files", `{}`); strings.Contains(list, ".atrui") || strings.Contains(list, ".ENV") {
		t.Errorf("list_files exposed protected entry: %q", list)
	}
	if out := box.call(context.Background(), "read_file", `{"path":"src/fixture.go"}`); strings.Contains(out, "sk-abcdefghijklmnopqrstuvwxyz") || !strings.Contains(out, "[REDACTED-") {
		t.Errorf("read_file did not redact secret token: %q", out)
	}

	if runtime.GOOS != "windows" {
		// Dangling symlink pointing outside the worktree must never allow a write.
		must(t, os.Symlink(filepath.Join(outside, "dangling.txt"), filepath.Join(dir, "src", "dangling.txt")))
		if out := box.call(context.Background(), "write_file", `{"path":"src/dangling.txt","content":"pwn"}`); !strings.HasPrefix(out, toolErrorPrefix) {
			t.Errorf("dangling symlink write allowed: %q", out)
		}
		if _, err := os.Stat(filepath.Join(outside, "dangling.txt")); err == nil {
			t.Error("dangling symlink created file outside worktree")
		}
	}
}
