package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func write(t *testing.T, root, name, body string) {
	t.Helper()
	full := filepath.Join(root, filepath.FromSlash(name))
	must(t, os.MkdirAll(filepath.Dir(full), 0o755))
	must(t, os.WriteFile(full, []byte(body), 0o644))
}

// goProjectWithTests makes a Go module whose test files hold n tests.
func goProjectWithTests(t *testing.T, n int) string {
	t.Helper()
	dir := t.TempDir()
	write(t, dir, "go.mod", "module example.com/big\n\ngo 1.22\n")
	var b strings.Builder
	b.WriteString("package big\n\nimport \"testing\"\n")
	for i := 0; i < n; i++ {
		fmt.Fprintf(&b, "\nfunc TestCase%d(t *testing.T) {}\n", i)
	}
	write(t, dir, "big_test.go", b.String())
	return dir
}

func TestTestsAreCountedInGoJavaScriptAndRust(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, "a_test.go", "package a\nfunc TestOne(t *testing.T) {}\nfunc TestTwo(t *testing.T) {}\nfunc helper() {}\n")
	write(t, dir, "web/x.test.ts", "describe('x', () => {\n  it('works', () => {})\n  test('also', () => {})\n  it.each([1,2])('many', () => {})\n})\n")
	write(t, dir, "src/lib.rs", "#[test]\nfn a() {}\n#[tokio::test]\nfn b() {}\n")
	write(t, dir, "node_modules/p/y.test.js", "it('skipped', () => {})\n")

	if got := countTests(dir); got != 2+3+2 {
		t.Errorf("counted %d tests, want 7 (node_modules is not counted)", got)
	}
}

func TestABigGoProjectGetsTheQuickGateAndASmallOneDoesNot(t *testing.T) {
	if !quickGateOn(goProjectWithTests(t, quickGateMinTests+10)) {
		t.Error("a project with more than 500 tests should be quick-gated")
	}
	if quickGateOn(goProjectWithTests(t, 20)) {
		t.Error("a small project should keep the full check on every task")
	}
}

func TestAGoTaskIsCheckedByTheTestsOfItsOwnPackages(t *testing.T) {
	dir := goProjectWithTests(t, 1)

	got := quickCheckFor(dir, []string{"internal/pool/ledger.go", "internal/pool/ledger_test.go", "cmd/app/"})

	want := "go vet ./cmd/app ./internal/pool && go test ./cmd/app ./internal/pool"
	if got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestATaskThatReachesTheTopFolderKeepsTheFullCheck(t *testing.T) {
	dir := goProjectWithTests(t, 1)
	for _, scope := range [][]string{{"main.go"}, {"."}, {"../x.go"}, {"a b.go"}, {"$(rm).go"}, nil} {
		if got := quickCheckFor(dir, scope); got != "" {
			t.Errorf("scope %v gave %q, want no quick check", scope, got)
		}
	}
}

func TestAPersonsQuickCommandWinsAndMayNameTheFiles(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, "package.json", `{"scripts":{"test":"vitest run"}}`)
	write(t, dir, "pnpm-lock.yaml", "")
	write(t, dir, ".atrui/quick-cmd", "pnpm exec vitest related --run {files}\n")

	if !quickGateOn(dir) {
		t.Error("a project with a quick command of its own should be quick-gated at any size")
	}
	if got := quickCheckFor(dir, []string{"src/a.ts", "src/b.ts"}); got != "pnpm exec vitest related --run 'src/a.ts' 'src/b.ts'" {
		t.Errorf("got %q", got)
	}
}

func TestQuickOffTurnsTheQuickGateOff(t *testing.T) {
	dir := goProjectWithTests(t, quickGateMinTests+10)
	write(t, dir, ".atrui/quick-cmd", "off\n")
	if quickGateOn(dir) {
		t.Error("quick-cmd containing off must disable the quick gate")
	}
}

func TestAProjectWithItsOwnTestCommandIsNotQuickGatedByGuesswork(t *testing.T) {
	dir := goProjectWithTests(t, quickGateMinTests+10)
	write(t, dir, ".atrui/test-cmd", "go test ./... -run Fast\n")
	if quickGateOn(dir) {
		t.Error("the person chose how this project is tested; Atrui must not change it by itself")
	}
}

func TestANodeProjectWithoutAQuickCommandIsNotQuickGated(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, "package.json", `{"scripts":{"test":"vitest run"}}`)
	for i := 0; i < 600; i++ {
		write(t, dir, fmt.Sprintf("t/a%d.test.ts", i), "it('x', () => {})\n")
	}
	if quickGateOn(dir) {
		t.Error("Atrui cannot know which Node tests are near a file, so it must not guess")
	}
}

func TestQuickGateAndSplitFilesRejectShellMetacharacters(t *testing.T) {
	bad := [][]string{
		{"pkg/$(id).go"},
		{"pkg/`id`.go"},
		{"pkg/a\nb.go"},
		{"pkg/a\rb.go"},
		{"pkg/a(b).go"},
		{"pkg/a\\b.go"},
		{"pkg/a#b.go"},
		{"-rf"},
		{"pkg/../other.go"},
	}

	goDir := goProjectWithTests(t, 1)
	for _, scope := range bad {
		if got := quickCheckFor(goDir, scope); got != "" {
			t.Errorf("go quickCheckFor(%v) = %q, want empty", scope, got)
		}
	}

	nodeDir := t.TempDir()
	write(t, nodeDir, "package.json", `{"scripts":{"test":"vitest run"}}`)
	write(t, nodeDir, ".atrui/quick-cmd", "pnpm exec vitest related --run {files}\n")
	for _, scope := range bad {
		if got := quickCheckFor(nodeDir, scope); got != "" {
			t.Errorf("custom quickCheckFor(%v) = %q, want empty", scope, got)
		}
	}

	for _, scope := range bad {
		if got := splitFiles("src/ok.go, " + scope[0]); len(got) != 0 {
			t.Errorf("splitFiles(%q) = %v, want nil", scope[0], got)
		}
	}
}
