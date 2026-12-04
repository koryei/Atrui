package main

import (
	"fmt"
	"strings"
	"testing"

	"github.com/koryei/atrui/internal/blackboard"
	"github.com/koryei/atrui/internal/harness"
)

// When the agent run finishes but no file comes back, the ticket's failure note
// must say what the run reported, so a person can tell "the agent wrote
// nothing" from "its files were left out".
func TestNothingToCommitKeepsWhatTheAgentRunReported(t *testing.T) {
	service := newFakeAgentRunService(t, "", nil) // a run that writes no files
	t.Setenv("AGENTRUN_BASE_URL", service.srv.URL+"/v2")
	for n := 1; n <= 10; n++ {
		t.Setenv(fmt.Sprintf("AGENTRUN_KEY_%d", n), fmt.Sprintf("key-%d", n))
	}
	f := newSwarmWith(t, agentRunRoster(), scopedTicket("T-1"))
	f.o.agents = harness.New()

	f.run()

	got := f.ticket("T-1")
	if got.Status != blackboard.StatusBlocked {
		t.Fatalf("ticket is %s, want blocked after three attempts that changed nothing", got.Status)
	}
	if !strings.Contains(got.Note, "nothing to commit") || !strings.Contains(got.Note, "0 file(s) written") {
		t.Errorf("note = %q, want it to say what the agent run reported", got.Note)
	}
}
