package profile

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func write(t *testing.T, dir, name, text string) {
	t.Helper()
	path := filepath.Join(dir, filepath.FromSlash(name))
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestThePurposeIsTheFirstRealParagraphOfTheReadme(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, "README.md", "# Remy\n\n[![CI](https://x/badge.svg)](https://x)\n\n![logo](logo.png)\n\n"+
		"Remy is a **personal assistant** that runs on your own computer and\nanswers through [Telegram](https://t.me).\n\n```sh\nnpm i\n```\n\nSecond paragraph.\n")

	p, err := Read(dir)
	if err != nil {
		t.Fatal(err)
	}
	want := "Remy is a personal assistant that runs on your own computer and answers through Telegram."
	if p.Purpose != want || p.PurposeFrom != "README.md" {
		t.Errorf("purpose = %q from %q, want %q", p.Purpose, p.PurposeFrom, want)
	}
}

func TestWithoutAReadmeTheManifestDescriptionIsUsed(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, "package.json", `{"name":"x","description":"A command line tool that renames photos by date."}`)

	p, _ := Read(dir)
	if p.Purpose != "A command line tool that renames photos by date." || p.PurposeFrom != "package.json" {
		t.Errorf("purpose = %q from %q", p.Purpose, p.PurposeFrom)
	}
}

func TestACodeOnlyReadmeSaysNothingRatherThanGuessing(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, "README.md", "# x\n\n```\nmake\n```\n\n| a | b |\n|---|---|\n")
	if p, _ := Read(dir); p.Purpose != "" {
		t.Errorf("purpose = %q, want none", p.Purpose)
	}
}

func TestTheStackFollowsTheFilesFound(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, "package.json", "{}")
	write(t, dir, "pnpm-lock.yaml", "")
	write(t, dir, "tsconfig.json", "{}")
	write(t, dir, "go.mod", "module x\n")
	write(t, dir, "Dockerfile", "FROM scratch\n")

	p, _ := Read(dir)
	if got := strings.Join(p.Stack, ","); got != "Go,pnpm,TypeScript,Docker" {
		t.Errorf("stack = %q", got)
	}
}

func TestTheOwnersWordsWinAndAreUsedAsWritten(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, "README.md", "# x\n\nA long README paragraph that says something else entirely.\n")
	write(t, dir, ".atrui/about.md", "Remy.plus is our consumer product.\nNever touch the billing folder.\n")

	p, _ := Read(dir)
	brief := p.Brief()
	if !strings.Contains(brief, "Remy.plus is our consumer product.\nNever touch the billing folder.") {
		t.Errorf("brief = %q", brief)
	}
	if strings.Contains(brief, "something else entirely") {
		t.Errorf("the README must not compete with the owner's words: %q", brief)
	}
	if got := p.Summary(); got != "Remy.plus is our consumer product." {
		t.Errorf("summary = %q", got)
	}
}

func TestAnAboutFileIsCapped(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, ".atrui/about.md", strings.Repeat("x", MaxAboutBytes*3))
	if p, _ := Read(dir); len(p.About) > MaxAboutBytes {
		t.Errorf("about is %d bytes", len(p.About))
	}
}

func TestAProjectWithNothingStillHasANameAndASaneSummary(t *testing.T) {
	dir := t.TempDir()
	p, err := Read(dir)
	if err != nil || p.Name != filepath.Base(dir) {
		t.Fatalf("profile = %+v, %v", p, err)
	}
	if !strings.Contains(p.Summary(), "No description yet") {
		t.Errorf("summary = %q", p.Summary())
	}
	if _, err := Read(filepath.Join(dir, "missing")); err == nil {
		t.Error("a missing folder should be an error")
	}
}

// The brief goes into the cached prompt prefix, so it must not change with the
// date, the commit or the number of files.
func TestTheBriefDoesNotChangeWhenOnlyTheCommitDoes(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, "README.md", "# x\n\nA service that turns receipts into spreadsheets for small shops.\n")
	for _, args := range [][]string{{"init", "-q"}, {"add", "."}, {"-c", "core.hooksPath=/dev/null", "-c", "user.name=t", "-c", "user.email=t@t", "commit", "-qm", "chore: one"}} {
		if out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
	}
	before, _ := Read(dir)

	write(t, dir, "more.txt", "x")
	exec.Command("git", "-C", dir, "add", ".").Run()
	exec.Command("git", "-C", dir, "-c", "core.hooksPath=/dev/null", "-c", "user.name=t", "-c", "user.email=t@t", "commit", "-qm", "chore: two").Run()
	after, _ := Read(dir)

	if before.Head == after.Head || before.Files == after.Files {
		t.Fatalf("test setup: head %q/%q files %d/%d should differ", before.Head, after.Head, before.Files, after.Files)
	}
	if before.Brief() != after.Brief() {
		t.Errorf("the brief changed with the commit:\n%q\n%q", before.Brief(), after.Brief())
	}
}

func TestRefreshSavesOnlyWhenSomethingChanged(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, "README.md", "# x\n\nA small program that watches a folder and uploads new files.\n")

	p, changed, err := Refresh(dir)
	if err != nil || !changed || p.Purpose == "" {
		t.Fatalf("first refresh: %+v changed=%v err=%v", p, changed, err)
	}
	if _, changed, _ := Refresh(dir); changed {
		t.Error("nothing changed, so nothing should be written")
	}
	if stored, ok := Load(dir); !ok || stored.Purpose != p.Purpose {
		t.Errorf("stored = %+v ok=%v", stored, ok)
	}

	write(t, dir, ".atrui/about.md", "Now described by its owner.")
	if _, changed, _ := Refresh(dir); !changed {
		t.Error("a new about.md must update the stored profile")
	}
}

func TestARustWorkspaceForTheBrowserIsNamedAsSuch(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, "Cargo.toml", "[workspace]\nmembers = [\"web\"]\n[workspace.package]\ndescription = \"A tiny physics playground\"\n")
	write(t, dir, ".cargo/config.toml", "[build]\ntarget = \"wasm32-unknown-unknown\"\n")

	p, _ := Read(dir)

	if got := strings.Join(p.Stack, ","); got != "Rust,Cargo workspace,WebAssembly" {
		t.Errorf("stack = %q", got)
	}
	if p.Purpose != "A tiny physics playground" {
		t.Errorf("purpose = %q", p.Purpose)
	}
}

func TestAPlainRustCrateIsNotCalledAWorkspaceOrWebAssembly(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, "Cargo.toml", "[package]\nname = \"solo\"\n")
	if p, _ := Read(dir); strings.Join(p.Stack, ",") != "Rust" {
		t.Errorf("stack = %v", p.Stack)
	}
}
