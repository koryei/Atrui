package main

import (
	"path/filepath"
	"strings"
	"testing"
)

// shapesWorkspace is a Rust workspace of two crates with a virtual root: the
// top Cargo.toml only lists the crates.
func shapesWorkspace(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	write(t, dir, "Cargo.toml", "[workspace]\nmembers = [\"crates/engine\", \"crates/ui\"]\n")
	write(t, dir, "crates/engine/Cargo.toml", "[package]\nname = \"shapes-engine\"\nversion = \"0.1.0\"\n\n[dependencies]\nserde = \"1\"\n")
	write(t, dir, "crates/engine/src/lib.rs", "pub fn area() {}\n")
	write(t, dir, "crates/ui/Cargo.toml", "[package]\nname = \"shapes_ui\"\n")
	return dir
}

func TestARustWorkspaceIsRecognisedAndTestedAsAWhole(t *testing.T) {
	dir := shapesWorkspace(t)
	if !isRustProject(dir) || !isRustWorkspace(dir) {
		t.Fatal("the workspace was not recognised")
	}
	if got := detectedCheck(dir); got != "cargo test --workspace --message-format=short" {
		t.Errorf("full check = %q", got)
	}
	if got := projectBuild(dir); got != "cargo build --workspace --message-format=short" {
		t.Errorf("build = %q", got)
	}
	if tools := projectTools(dir); len(tools) != 1 || tools[0] != "cargo" {
		t.Errorf("tools = %v, want cargo", tools)
	}
}

func TestASingleCrateIsNotAWorkspaceButUsesTheSameCommand(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, "Cargo.toml", "[package]\nname = \"solo\"\n")
	if isRustWorkspace(dir) || detectedCheck(dir) != rustTestCommand {
		t.Fatalf("workspace = %v, check = %q", isRustWorkspace(dir), detectedCheck(dir))
	}
}

func TestATaskInAWorkspaceGetsTheTestsOfItsOwnCrates(t *testing.T) {
	dir := shapesWorkspace(t)
	got := quickCheckFor(dir, []string{"crates/engine/src/lib.rs", "crates/ui/src/main.rs"})
	if got != "cargo test -p shapes-engine -p shapes_ui --message-format=short" {
		t.Errorf("quick check = %q", got)
	}
	if got := quickCheckFor(dir, []string{"README.md"}); got != "" {
		t.Errorf("a file outside every crate has no narrow check, got %q", got)
	}
	if got := quickCheckFor(dir, []string{"crates/engine/../ui/x.rs"}); got != "" {
		t.Errorf("a path that climbs out must not get a check, got %q", got)
	}
}

func TestAPersonsQuickCommandCanNameTheCrate(t *testing.T) {
	dir := shapesWorkspace(t)
	write(t, dir, ".atrui/quick-cmd", "cargo test -p {pkg}\n")

	if got := quickCheckFor(dir, []string{"crates/engine/src/lib.rs"}); got != "cargo test -p shapes-engine" {
		t.Errorf("one crate: %q", got)
	}
	got := quickCheckFor(dir, []string{"crates/engine/src/lib.rs", "crates/ui/src/lib.rs"})
	if got != "cargo test -p shapes-engine -p shapes_ui" {
		t.Errorf("two crates need one -p each: %q", got)
	}
	if got := quickCheckFor(dir, []string{"docs/"}); got != "" {
		t.Errorf("with no crate the full check is kept, got %q", got)
	}
	write(t, dir, ".atrui/quick-cmd", "cargo test {pkg} # {files}\n")
	if got := quickCheckFor(dir, []string{"crates/ui/src/lib.rs"}); got != "cargo test shapes_ui # 'crates/ui/src/lib.rs'" {
		t.Errorf("bare placeholders: %q", got)
	}
}

func TestAWorkspaceCanBeTheQuickGateWithItsOwnCommand(t *testing.T) {
	dir := shapesWorkspace(t)
	write(t, dir, ".atrui/quick-cmd", "cargo test -p {pkg}\n")
	if !quickGateOn(dir) {
		t.Fatal("a person's quick command should switch the quick gate on")
	}
}

func TestAWebAssemblyProjectIsRecognisedFromItsFiles(t *testing.T) {
	cases := map[string]map[string]string{
		"config": {"Cargo.toml": "[package]\nname = \"a\"\n", ".cargo/config.toml": "[build]\ntarget = \"wasm32-unknown-unknown\"\n"},
		"deps":   {"Cargo.toml": "[package]\nname = \"a\"\n[dependencies]\nwasm-bindgen = \"0.2\"\n"},
		"member": {"Cargo.toml": "[workspace]\nmembers = [\"web\"]\n", "web/Cargo.toml": "[package]\nname = \"web\"\n[dependencies]\nwasm-bindgen = \"0.2\"\n"},
	}
	for name, files := range cases {
		dir := t.TempDir()
		for file, body := range files {
			write(t, dir, file, body)
		}
		if !isWasmProject(dir) {
			t.Errorf("%s: not recognised as WebAssembly", name)
		}
	}
	plain := t.TempDir()
	write(t, plain, "Cargo.toml", "[package]\nname = \"a\"\n")
	if isWasmProject(plain) {
		t.Error("a plain crate was taken for WebAssembly")
	}
}

func TestWebAssemblyThatCannotRunItsTestsHereIsOnlyChecked(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, "Cargo.toml", "[package]\nname = \"a\"\n")
	write(t, dir, ".cargo/config.toml", "[build]\ntarget = \"wasm32-unknown-unknown\"\n")
	if got := detectedCheck(dir); got != rustCheckCommand {
		t.Errorf("check = %q, want a compile check, since the tests cannot run here", got)
	}
	write(t, dir, ".cargo/config.toml", "[build]\ntarget = \"wasm32-unknown-unknown\"\n[target.wasm32-unknown-unknown]\nrunner = \"wasm-bindgen-test-runner\"\n")
	if got := detectedCheck(dir); got != rustTestCommand {
		t.Errorf("with a runner the tests run: %q", got)
	}
}

func TestACrateForTheBrowserIsAlsoBuiltForIt(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, "Cargo.toml", "[package]\nname = \"a\"\n[dependencies]\nwasm-bindgen = \"0.2\"\n")
	if got := projectBuild(dir); !strings.Contains(got, "--target wasm32-unknown-unknown") {
		t.Errorf("build = %q", got)
	}
}

func TestAPackageNameIsReadOnlyFromThePackageTable(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, "Cargo.toml", "[dependencies]\nname = \"not-this\"\n[package]\nversion = \"1\"\nname = \"real\"\n[[bin]]\nname = \"tool\"\n")
	if got := cargoPackageName(filepath.Join(dir, "Cargo.toml")); got != "real" {
		t.Errorf("name = %q", got)
	}
}
