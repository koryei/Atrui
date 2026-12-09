package main

import (
	"context"
	"strings"
	"testing"
)

// commitOn commits the given files on the branch checked out in the fixture and
// returns the new commit.
func commitOn(t *testing.T, f *swarmFixture, subject string, files map[string]string) string {
	t.Helper()
	for name, body := range files {
		write(t, f.repo, name, body)
		git(t, f.repo, "add", name)
	}
	git(t, f.repo, "commit", "-q", "-m", subject)
	return git(t, f.repo, "rev-parse", "HEAD")
}

func TestProjectBuildIsFoundFromWhatTheProjectIsMadeOf(t *testing.T) {
	goDir := t.TempDir()
	write(t, goDir, "go.mod", "module x\n")
	nodeDir := t.TempDir()
	write(t, nodeDir, "package.json", `{"scripts":{"build":"tsc","test":"vitest"}}`)
	write(t, nodeDir, "pnpm-lock.yaml", "")
	noBuild := t.TempDir()
	write(t, noBuild, "package.json", `{"scripts":{"test":"vitest"}}`)
	rust := t.TempDir()
	write(t, rust, "Cargo.toml", "[package]\n")

	for dir, want := range map[string]string{goDir: "go build ./...", nodeDir: "pnpm run build", noBuild: "", rust: "cargo build --workspace --message-format=short", t.TempDir(): ""} {
		if got := projectBuild(dir); got != want {
			t.Errorf("projectBuild(%s) = %q, want %q", dir, got, want)
		}
	}
}

func TestWarningsAreFoundButNoiseAndDependencyNoticesAreNot(t *testing.T) {
	output := strings.Join([]string{
		"npm WARN deprecated left-pad@1.0.0: use something else",
		"warning: unused variable `x` in src/lib.rs",
		"Compiled with 0 warnings",
		"src/a.ts(3,1): warning TS6133: 'y' is declared but never used.",
		"pnpm warn deprecated glob@7",
		"all good",
	}, "\n")

	got := warningsIn(output)

	if len(got) != 2 || !strings.Contains(got[0], "unused variable") || !strings.Contains(got[1], "TS6133") {
		t.Errorf("warnings = %v", got)
	}
}

func TestAChecksFailureIsDescribedByTheStepThatFailed(t *testing.T) {
	built := qaChecks{BuildRan: true, BuildOK: true, TestsRan: true, TestsOK: false, TestOutput: "FAIL TestX"}
	if !built.failed() || !strings.Contains(built.failureText(), "tests failed") {
		t.Errorf("checks = %+v: %q", built, built.failureText())
	}
	broken := qaChecks{BuildRan: true, BuildOutput: "undefined: Foo"}
	if !broken.failed() || !strings.Contains(broken.failureText(), "build failed") {
		t.Errorf("checks = %+v", broken)
	}
	if (qaChecks{}).failed() {
		t.Error("a project with no build and no tests has nothing that failed")
	}
}

func TestLeftoversAddedByTheGoalAreFoundUnlessLaterFixed(t *testing.T) {
	f := newSwarm(t)
	f.o.repo = f.repo
	first := commitOn(t, f, "feat: add pages", map[string]string{
		"src/home.go":     "package src\n\n// TODO wire this to the database\nfunc Home() {}\n",
		"src/about.go":    "package src\n\nfunc About() string { return \"Lorem ipsum dolor sit amet\" }\n",
		"src/done.go":     "package src\n\n// FIXME later\nfunc Done() {}\n",
		"src/x_test.go":   "package src\n\n// TODO test more\n",
		"docs/notes.md":   "TODO write docs\n",
		"src/clean.go":    "package src\n\nfunc Clean() {}\n",
		"src/panics.go":   "package src\n\nfunc P() { panic(\"not implemented\") }\n",
		"src/old_todo.go": "package src\n\nfunc Old() {}\n",
	})
	tip := commitOn(t, f, "fix: finish done", map[string]string{"src/done.go": "package src\n\nfunc Done() {}\n"})

	found := f.o.scanLeftovers(context.Background(), []string{first, tip}, tip)

	files := map[string]bool{}
	for _, l := range found {
		files[l.File] = true
	}
	for _, want := range []string{"src/home.go", "src/about.go", "src/panics.go"} {
		if !files[want] {
			t.Errorf("%s was not reported: %+v", want, found)
		}
	}
	for _, never := range []string{"src/done.go", "src/x_test.go", "docs/notes.md", "src/clean.go"} {
		if files[never] {
			t.Errorf("%s should not be reported: %+v", never, found)
		}
	}
}

func TestAComponentNothingUsesIsFoundAndOneThatIsMountedIsNot(t *testing.T) {
	f := newSwarm(t)
	f.o.repo = f.repo
	sha := commitOn(t, f, "feat: add components", map[string]string{
		"src/Lonely.tsx":    "export const Lonely = () => null\n",
		"src/Mounted.tsx":   "export const Mounted = () => null\n",
		"src/App.tsx":       "import { Mounted } from './Mounted'\nexport const App = () => <Mounted />\n",
		"src/pages/faq.tsx": "export default () => null\n",
	})

	found := f.o.unusedComponents(context.Background(), []string{sha}, sha)

	if len(found) != 1 || found[0].File != "src/Lonely.tsx" {
		t.Errorf("found = %+v, want only src/Lonely.tsx (App and pages are entry points, Mounted is imported)", found)
	}
}

func TestTheChangedFilesAreListedBiggestFirst(t *testing.T) {
	f := newSwarm(t)
	f.o.repo = f.repo
	sha := commitOn(t, f, "feat: add", map[string]string{"a.txt": "1\n", "b.txt": "1\n2\n3\n"})

	got := describeFiles(f.o.goalFiles(context.Background(), []string{sha}))

	if !strings.HasPrefix(got, "b.txt (+3 -0)") || !strings.Contains(got, "a.txt (+1 -0)") {
		t.Errorf("got %q", got)
	}
}

func TestLeftoversBecomeOneSmallFixTaskPerFile(t *testing.T) {
	tickets := leftoverTickets([]leftover{
		{File: "src/a.go", Line: "// TODO one"}, {File: "src/a.go", Line: "// TODO two"}, {File: "src/b.go", Line: "lorem ipsum"},
	}, 5)
	if len(tickets) != 2 || tickets[0].FileScope[0] != "src/a.go" || !strings.HasPrefix(tickets[0].Title, "Fix: ") {
		t.Errorf("tickets = %+v", tickets)
	}
	if got := leftoverTickets([]leftover{{File: "a"}, {File: "b"}, {File: "c"}}, 2); len(got) != 2 {
		t.Errorf("the limit was not kept: %d", len(got))
	}
}

// A name is text to look for, never an option: -e keeps a file called "-v" from
// being read as a flag by git grep.
func TestALookedUpNameIsNeverReadAsAGitOption(t *testing.T) {
	var ran [][]string
	o := &orchestrator{repo: "/tmp/project"}
	o.cfg.Run = func(_ context.Context, dir, name string, args ...string) (string, error) {
		ran = append(ran, append([]string{name}, args...))
		return "", nil
	}

	o.mentionedElsewhere(context.Background(), "abc1234", "-v", "own.txt")

	if len(ran) != 1 {
		t.Fatalf("ran %d commands, want 1: %v", len(ran), ran)
	}
	args := ran[0]
	next := 0
	found := false
	for i, arg := range args {
		if arg == "-e" {
			next, found = i+1, true
		}
	}
	if !found || next >= len(args) || args[next] != "-v" {
		t.Fatalf("the name is not behind -e: %v", args)
	}
}
