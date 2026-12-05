package contract

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const poolContract = `// Package pool hands out seats.
package pool

import "time"

// Seat is one login.
type Seat struct {
	ID     string // the name
	secret string
}

type hidden struct{}

// Pool hands out seats.
type Pool interface {
	Acquire() (Seat, error)
	internal()
}

const Max = 3

const small = 1

// Open opens it.
func Open(path string) (Pool, error) { return nil, nil }

func helper() time.Duration { return 0 }
`

func writeContract(t testing.TB, root, rel, body string) string {
	t.Helper()
	path := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestGetPrintsOnlyExportedSignatures(t *testing.T) {
	root := t.TempDir()
	writeContract(t, root, "internal/pool/interface.go", poolContract)
	c, err := New(root)
	if err != nil {
		t.Fatal(err)
	}
	text, err := c.Get("pool")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"package pool", "type Seat struct", "ID string", "type Pool interface", "Acquire() (Seat, error)", "const Max = 3", "func Open(path string) (Pool, error)"} {
		if !strings.Contains(text, want) {
			t.Errorf("contract lacks %q:\n%s", want, text)
		}
	}
	for _, unwanted := range []string{"secret", "hidden", "internal()", "small", "helper", "return nil", "Seat is one login", "the name", "import"} {
		if strings.Contains(text, unwanted) {
			t.Errorf("contract leaks %q:\n%s", unwanted, text)
		}
	}
}

func TestNameForms(t *testing.T) {
	root := t.TempDir()
	writeContract(t, root, "internal/pool/interface.go", poolContract)
	c, _ := New(root)
	for _, name := range []string{"pool", "internal/pool", "internal/pool/", "internal/pool/interface.go", "./internal/pool"} {
		if _, err := c.Get(name); err != nil {
			t.Errorf("Get(%q): %v", name, err)
		}
	}
	if _, err := c.Get("nope"); !errors.Is(err, ErrNoContract) {
		t.Errorf("unknown package: err = %v", err)
	}
}

func TestChangedFileIsReadAgain(t *testing.T) {
	root := t.TempDir()
	path := writeContract(t, root, "internal/pool/interface.go", "package pool\n\nconst A = 1\n")
	c, _ := New(root)
	first, _ := c.Get("pool")

	os.WriteFile(path, []byte("package pool\n\nconst B = 2\n"), 0o644)
	later := time.Now().Add(time.Second)
	os.Chtimes(path, later, later)
	second, _ := c.Get("pool")
	if first == second || !strings.Contains(second, "B = 2") {
		t.Fatalf("stale contract after change: %q", second)
	}
}

func TestNewPackageIsFound(t *testing.T) {
	root := t.TempDir()
	c, _ := New(root)
	writeContract(t, root, "internal/web/interface.go", "package web\n\nconst Addr = \":3000\"\n")
	if _, err := c.Get("web"); err != nil {
		t.Fatalf("package added after New not found: %v", err)
	}
}

func TestAllIsSortedAndSkipsHiddenFolders(t *testing.T) {
	root := t.TempDir()
	writeContract(t, root, "internal/web/interface.go", "package web\n\nconst W = 1\n")
	writeContract(t, root, "internal/bus/interface.go", "package bus\n\nconst B = 1\n")
	writeContract(t, root, ".atrui/worktrees/x/internal/bus/interface.go", "package bus\n\nconst Copy = 1\n")
	c, _ := New(root)

	all := c.All()
	bus, web := strings.Index(all, "internal/bus/interface.go"), strings.Index(all, "internal/web/interface.go")
	if bus < 0 || web < 0 || bus > web {
		t.Fatalf("contracts missing or out of order:\n%s", all)
	}
	if strings.Contains(all, "Copy") {
		t.Fatal("a contract inside a hidden folder was included")
	}
	if got := c.Packages(); len(got) != 2 || got[0] != "internal/bus" {
		t.Fatalf("packages = %v", got)
	}
	if c.All() != all {
		t.Fatal("All is not stable between calls")
	}
}

func TestAmbiguousShortName(t *testing.T) {
	root := t.TempDir()
	writeContract(t, root, "a/store/interface.go", "package store\n")
	writeContract(t, root, "b/store/interface.go", "package store\n")
	c, _ := New(root)
	if _, err := c.Get("store"); err == nil {
		t.Fatal("an ambiguous name was answered")
	}
	if _, err := c.Get("a/store"); err != nil {
		t.Fatal(err)
	}
}

func TestNewRejectsMissingFolder(t *testing.T) {
	if _, err := New(filepath.Join(t.TempDir(), "missing")); err == nil {
		t.Fatal("a missing folder was accepted")
	}
}

// TestRealContractsParse checks every contract in this repository can be read.
func TestRealContractsParse(t *testing.T) {
	c, err := New("../..")
	if err != nil {
		t.Fatal(err)
	}
	for _, pkg := range c.Packages() {
		if _, err := c.Get(pkg); err != nil {
			t.Errorf("%s: %v", pkg, err)
		}
	}
	if text, _ := c.Get("bus"); !strings.Contains(text, "type Bus interface") {
		t.Errorf("bus contract looks wrong:\n%s", text)
	}
}
