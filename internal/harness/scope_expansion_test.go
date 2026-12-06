package harness

import "testing"

// A worker asked to change one file often needs the shared helper beside it and
// the test that proves it. Those writes are accepted, because discarding them
// is how a finished task reports "0 file(s) written" and nothing to commit.
func TestAWorkerMayWriteTheHelpersAndTestsBesideItsFile(t *testing.T) {
	box := newToolbox(t.TempDir(), []string{"apps/cli/src/commands/convert.ts"}, "")

	for _, rel := range []string{
		"apps/cli/src/commands/convert.ts", // the file itself
		"apps/cli/src/currency.ts",         // the shared helper one folder up
		"apps/cli/src/commands/convert.test.ts",
		"apps/cli/src/currency.test.ts",
		"apps/cli/src/commands/convert.spec.ts",
	} {
		if !box.inScope(rel) {
			t.Errorf("%s was refused, but it is part of the same change", rel)
		}
	}
}

// A Go package is a folder, so a new file in it is part of the same change.
func TestANewFileInTheSameGoPackageIsAccepted(t *testing.T) {
	box := newToolbox(t.TempDir(), []string{"internal/pool/interface.go"}, "")

	for _, rel := range []string{"internal/pool/impl_seat.go", "internal/pool/interface_test.go"} {
		if !box.inScope(rel) {
			t.Errorf("%s was refused, but it is in the same package", rel)
		}
	}
}

// A file in a folder that has nothing to do with the ticket is still refused,
// so widening the scope does not turn into "write anywhere".
func TestAnUnrelatedFolderIsStillRefused(t *testing.T) {
	box := newToolbox(t.TempDir(), []string{"apps/cli/src/commands/convert.ts"}, "")

	for _, rel := range []string{
		"server/db/schema.sql",
		"apps/web/pages/index.tsx",
		"apps/cli/package.json",
		"README.md",
	} {
		if box.inScope(rel) {
			t.Errorf("%s was accepted, but it has nothing to do with the ticket", rel)
		}
	}
}

// A ticket scoped to a file at the repository root does not get the whole
// repository: at the root, "the same folder" is everything.
func TestARootFileScopeDoesNotOpenTheWholeRepository(t *testing.T) {
	box := newToolbox(t.TempDir(), []string{"notes.txt"}, "")

	if !box.inScope("notes.txt") {
		t.Error("the scoped file itself was refused")
	}
	for _, rel := range []string{"main.go", "notes.txt.bak", "package.json"} {
		if box.inScope(rel) {
			t.Errorf("%s was accepted from a root-file scope", rel)
		}
	}
}

// Secrets, git's folder and Atrui's own state are never in scope, however the
// ticket is scoped.
func TestProtectedPathsAreNeverInScope(t *testing.T) {
	box := newToolbox(t.TempDir(), []string{"apps/cli/src/commands/convert.ts"}, "")

	for _, rel := range []string{
		"apps/cli/src/commands/.env",
		"apps/cli/src/commands/.env.local",
		"apps/cli/src/.git/config",
		"apps/cli/src/.atrui/test-cmd",
	} {
		if box.inScope(rel) {
			t.Errorf("%s was accepted, but it is protected", rel)
		}
	}
}

// A test file is recognised by the name it tests, not by the folder it sits in,
// because projects keep tests both beside the code and in a __tests__ folder.
func TestATestFileIsRecognisedWhereverItLives(t *testing.T) {
	box := newToolbox(t.TempDir(), []string{"src/currency.ts"}, "")

	for _, rel := range []string{"src/currency.test.ts", "src/__tests__/currency.test.ts", "src/currency.spec.ts"} {
		if !box.inScope(rel) {
			t.Errorf("%s was refused, but it tests the scoped file", rel)
		}
	}
	// A file that merely shares the name is not a test for it.
	if box.inScope("other/currency.ts") {
		t.Error("a same-named file in an unrelated folder was accepted")
	}
}
