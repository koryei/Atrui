package main

import (
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

// Rust and WebAssembly projects. A Rust project is told apart by its
// Cargo.toml. A "workspace" is a folder of several crates (packages) that are
// built and tested together; WebAssembly (wasm32) projects are Rust projects
// that are compiled for the browser, and need one extra thought: their tests
// cannot always run on this computer.

const (
	// rustTestCommand runs every crate's tests. It works for a single crate
	// too, so one command covers both shapes of project. The short message
	// format prints each compiler problem on one line, which is easier for an
	// agent to act on and for Atrui to tell apart from the next one.
	rustTestCommand = "cargo test --workspace --message-format=short"
	// rustBuildCommand builds every crate.
	rustBuildCommand = "cargo build --workspace --message-format=short"
	// rustCheckCommand is the stand-in for tests where tests cannot run: it
	// compiles everything, including the test code.
	rustCheckCommand = "cargo check --workspace --all-targets --message-format=short"
)

func isRustProject(dir string) bool { return exists(filepath.Join(dir, "Cargo.toml")) }

// isRustWorkspace is true when the top Cargo.toml declares a [workspace].
func isRustWorkspace(dir string) bool {
	for _, line := range strings.Split(readSmallFile(filepath.Join(dir, "Cargo.toml")), "\n") {
		if line = strings.TrimSpace(line); line == "[workspace]" || strings.HasPrefix(line, "[workspace.") {
			return true
		}
	}
	return false
}

// readSmallFile reads a configuration file, or "" when it is missing or huge.
func readSmallFile(file string) string {
	info, err := os.Stat(file)
	if err != nil || info.Size() > 1<<20 {
		return ""
	}
	data, err := os.ReadFile(file)
	if err != nil {
		return ""
	}
	return string(data)
}

// cargoConfigs are the files where a project can set its default target.
func cargoConfig(dir string) string {
	return readSmallFile(filepath.Join(dir, ".cargo", "config.toml")) + "\n" + readSmallFile(filepath.Join(dir, ".cargo", "config"))
}

// rustManifests lists the project's Cargo.toml files: the top one and those of
// crates one or two folders down (where workspaces keep them).
func rustManifests(dir string) []string {
	list := []string{filepath.Join(dir, "Cargo.toml")}
	for _, pattern := range []string{"*/Cargo.toml", "*/*/Cargo.toml"} {
		found, _ := filepath.Glob(filepath.Join(dir, pattern))
		for _, f := range found {
			rel := filepath.ToSlash(strings.TrimPrefix(f, dir))
			if strings.Contains(rel, "/target/") || strings.Contains(rel, "/node_modules/") || strings.Contains(rel, "/.") {
				continue
			}
			list = append(list, f)
		}
	}
	return list
}

var wasmMark = regexp.MustCompile(`wasm32|wasm-bindgen|wasm-pack|wasm_bindgen`)

// isWasmProject is true when the project is compiled for WebAssembly: it says
// so in its build settings, its toolchain file or one of its crates.
func isWasmProject(dir string) bool {
	if !isRustProject(dir) {
		return false
	}
	if wasmMark.MatchString(cargoConfig(dir)) || wasmMark.MatchString(readSmallFile(filepath.Join(dir, "rust-toolchain.toml"))) {
		return true
	}
	for _, manifest := range rustManifests(dir) {
		if wasmMark.MatchString(readSmallFile(manifest)) {
			return true
		}
	}
	return false
}

var defaultWasmTarget = regexp.MustCompile(`(?m)^\s*target\s*=\s*"wasm32`)

// testsCannotRunHere is true for a project that builds for WebAssembly by
// default and has no runner configured: `cargo test` would try to run a
// browser program as if it were a normal one and fail every time.
func testsCannotRunHere(dir string) bool {
	config := cargoConfig(dir)
	return defaultWasmTarget.MatchString(config) && !strings.Contains(config, "runner")
}

// rustCheck is the test command for a Rust project.
func rustCheck(dir string) string {
	if testsCannotRunHere(dir) {
		return rustCheckCommand
	}
	return rustTestCommand
}

// rustBuild is the build command for a Rust project. A WebAssembly crate that
// does not build for the browser by default is also compiled for it, since that
// is the build that matters.
func rustBuild(dir string) string {
	if isWasmProject(dir) && !defaultWasmTarget.MatchString(cargoConfig(dir)) && !isRustWorkspace(dir) {
		return "cargo build --target wasm32-unknown-unknown --message-format=short"
	}
	return rustBuildCommand
}

var (
	packageName = regexp.MustCompile(`^\s*name\s*=\s*"([^"]+)"`)
	safeName    = regexp.MustCompile(`^[A-Za-z0-9_\-]+$`)
)

// cargoPackageName reads the name of the crate a Cargo.toml describes, or "" for
// a manifest that only describes a workspace.
func cargoPackageName(manifest string) string {
	inPackage := false
	for _, line := range strings.Split(readSmallFile(manifest), "\n") {
		trimmed := strings.TrimSpace(line)
		switch {
		case strings.HasPrefix(trimmed, "["):
			inPackage = trimmed == "[package]"
		case inPackage:
			if m := packageName.FindStringSubmatch(line); m != nil && safeName.MatchString(m[1]) {
				return m[1]
			}
		}
	}
	return ""
}

// rustPackagesOf names the crates a task's files belong to. A file belongs to
// the crate whose Cargo.toml is nearest above it. It returns nothing when any
// entry has no crate, or is not a plain path: no narrow answer is better than
// a wrong one.
func rustPackagesOf(dir string, scope []string) []string {
	seen := map[string]bool{}
	for _, entry := range scope {
		entry, ok := plainScopeEntry(entry)
		if !ok {
			return nil
		}
		name := ""
		for folder := path.Dir(strings.TrimSuffix(entry, "/") + "/x"); name == ""; folder = path.Dir(folder) {
			name = cargoPackageName(filepath.Join(dir, filepath.FromSlash(folder), "Cargo.toml"))
			if folder == "." || folder == "/" {
				break
			}
		}
		if name == "" {
			return nil
		}
		seen[name] = true
	}
	var list []string
	for n := range seen {
		list = append(list, n)
	}
	sort.Strings(list)
	return list
}

// plainScopeEntry cleans one file-scope entry and says whether it is a plain
// relative path (no wildcards, no shell characters, nothing outside the project).
func plainScopeEntry(entry string) (string, bool) {
	entry = strings.TrimSpace(filepath.ToSlash(entry))
	if entry == "" || strings.ContainsAny(entry, " *?[]{}$\"'`;&|<>") || strings.HasPrefix(entry, "/") || strings.Contains(entry, "..") {
		return "", false
	}
	return entry, true
}

// expandPackages fills "{pkg}" in a quick command. "-p {pkg}" becomes one -p
// per crate (cargo wants it that way); a bare "{pkg}" becomes the names
// separated by spaces. It returns "" when the command needs crates and the
// task's files have none.
func expandPackages(command string, packages []string) string {
	if !strings.Contains(command, "{pkg}") {
		return command
	}
	if len(packages) == 0 {
		return ""
	}
	for _, flag := range []string{"-p", "--package"} {
		var each []string
		for _, p := range packages {
			each = append(each, flag+" "+p)
		}
		command = strings.ReplaceAll(command, flag+" {pkg}", strings.Join(each, " "))
	}
	return strings.ReplaceAll(command, "{pkg}", strings.Join(packages, " "))
}

// rustQuickCheck is the automatic quick check for a task in a Rust workspace:
// the tests of just the crates its files belong to.
func rustQuickCheck(dir string, scope []string) string {
	if !isRustWorkspace(dir) || testsCannotRunHere(dir) {
		return ""
	}
	packages := rustPackagesOf(dir, scope)
	if len(packages) == 0 {
		return ""
	}
	return expandPackages("cargo test -p {pkg} --message-format=short", packages)
}
