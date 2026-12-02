package sandbox

import (
	"context"
	"errors"
	"os"
	"runtime"
	"strings"
	"testing"
)

func TestScopesOverlap(t *testing.T) {
	cases := []struct {
		a, b string
		want bool
	}{
		{"internal/pool/", "internal/pool/seat.go", true},
		{"internal/pool", "internal/pool", true},
		{"./internal/pool/", "internal/pool", true},
		{"internal/pool", "internal/pooling", false},
		{"internal/pool", "internal/web", false},
		{"", "internal/web", true}, // empty means the whole repo
		{".", "anything", true},
	}
	for _, c := range cases {
		if got := ScopesOverlap([]string{c.a}, []string{c.b}); got != c.want {
			t.Errorf("ScopesOverlap(%q, %q) = %v, want %v", c.a, c.b, got, c.want)
		}
	}
}

func TestCreateEnvRefusesOverlappingScope(t *testing.T) {
	env := New(t.TempDir())
	ctx := context.Background()

	if _, err := env.CreateEnv(ctx, Spec{TicketID: "T-1", FileScope: []string{"internal/pool/"}}); err != nil {
		t.Fatal(err)
	}

	_, err := env.CreateEnv(ctx, Spec{TicketID: "T-2", FileScope: []string{"internal/pool/seat.go"}})
	var scopeErr *ScopeError
	if !errors.As(err, &scopeErr) || !errors.Is(err, ErrScopeConflict) {
		t.Fatalf("err = %v, want a *ScopeError matching ErrScopeConflict", err)
	}
	if scopeErr.Conflicts[0].HeldBy != "T-1" {
		t.Errorf("held by %q, want T-1", scopeErr.Conflicts[0].HeldBy)
	}
	if got := env.CheckScope([]string{"internal/pool/"}); len(got) != 1 {
		t.Errorf("CheckScope found %d conflicts, want 1", len(got))
	}
}

func TestDestroyEnvFreesScopeAndFolder(t *testing.T) {
	env := New(t.TempDir())
	ctx := context.Background()
	created, err := env.CreateEnv(ctx, Spec{TicketID: "T-1", FileScope: []string{"a/"}})
	if err != nil {
		t.Fatal(err)
	}

	if err := env.DestroyEnv(ctx, created.ID); err != nil {
		t.Fatal(err)
	}
	if _, statErr := os.Stat(created.Path); !os.IsNotExist(statErr) {
		t.Errorf("folder still exists: %v", statErr)
	}
	if got := env.CheckScope([]string{"a/"}); len(got) != 0 {
		t.Errorf("scope still claimed: %v", got)
	}
	if err := env.DestroyEnv(ctx, created.ID); !errors.Is(err, ErrUnknownEnv) {
		t.Errorf("second destroy: err = %v, want ErrUnknownEnv", err)
	}
}

func TestCreateEnvValidatesSpec(t *testing.T) {
	env := New(t.TempDir())
	bad := []Spec{
		{TicketID: "", FileScope: []string{"a/"}},
		{TicketID: "../escape", FileScope: []string{"a/"}},
		{TicketID: "T-1"}, // no file scope
	}
	for _, spec := range bad {
		if _, err := env.CreateEnv(context.Background(), spec); !errors.Is(err, ErrInvalidSpec) {
			t.Errorf("spec %+v: err = %v, want ErrInvalidSpec", spec, err)
		}
	}
}

func TestCreateEnvRejectsDuplicateTicket(t *testing.T) {
	env := New(t.TempDir())
	spec := Spec{TicketID: "T-1", FileScope: []string{"a/"}}
	if _, err := env.CreateEnv(context.Background(), spec); err != nil {
		t.Fatal(err)
	}
	if _, err := env.CreateEnv(context.Background(), spec); !errors.Is(err, ErrEnvExists) {
		t.Errorf("err = %v, want ErrEnvExists", err)
	}
}

func TestRunCmdRunsInsideEnvironmentFolder(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses sh")
	}
	env := New(t.TempDir())
	ctx := context.Background()
	created, err := env.CreateEnv(ctx, Spec{TicketID: "T-1", FileScope: []string{"a/"}})
	if err != nil {
		t.Fatal(err)
	}

	ok, err := env.RunCmd(ctx, created.ID, "sh", "-c", "pwd")
	if err != nil || ok.ExitCode != 0 {
		t.Fatalf("pwd: result %+v, err %v", ok, err)
	}
	if !strings.HasSuffix(strings.TrimSpace(ok.Stdout), "T-1") {
		t.Errorf("ran in %q, want a folder ending in T-1", ok.Stdout)
	}

	failed, err := env.RunCmd(ctx, created.ID, "sh", "-c", "echo oops >&2; exit 3")
	if err != nil {
		t.Fatalf("a failing command should not be a Go error: %v", err)
	}
	if failed.ExitCode != 3 || !strings.Contains(failed.Stderr, "oops") {
		t.Errorf("result = %+v, want exit 3 with stderr", failed)
	}

	if _, err := env.RunCmd(ctx, "nope", "sh"); !errors.Is(err, ErrUnknownEnv) {
		t.Errorf("unknown env: err = %v", err)
	}
}
