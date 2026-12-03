package harness

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestOpenCodeInvocation(t *testing.T) {
	inv := buildOpenCodeInvocation("opencode", Request{Prompt: "do it", WorkDir: "/w", Model: "acme/fast-1"})
	want := []string{"run", "--auto", "--model", "acme/fast-1", "do it"}
	if inv.Name != "opencode" || inv.Dir != "/w" || len(inv.Args) != len(want) {
		t.Fatalf("invocation = %+v", inv)
	}
	for i := range want {
		if inv.Args[i] != want[i] {
			t.Errorf("arg %d = %q, want %q", i, inv.Args[i], want[i])
		}
	}
	// Without a model the CLI's own default is used.
	if got := buildOpenCodeInvocation("opencode", Request{Prompt: "p"}).Args; len(got) != 3 || got[2] != "p" {
		t.Errorf("args without a model = %v", got)
	}
}

func TestOpenCodeRunsWithoutASeatHome(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the stand-in program is a shell script")
	}
	bin := filepath.Join(t.TempDir(), "opencode")
	must(t, os.WriteFile(bin, []byte("#!/bin/sh\necho \"args: $@\"\n"), 0o755))
	h := NewWith(opencodeAdapter{bin: bin})

	res, err := h.ExecuteTicket(context.Background(), Request{TicketID: "T-1", Prompt: "p", Agent: AgentOpenCode, WorkDir: t.TempDir()})
	if err != nil || !res.Success {
		t.Fatalf("result %+v, err %v", res, err)
	}
}
