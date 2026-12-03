package pool

import (
	"errors"
	"strings"
	"testing"
)

func TestForceOverridesTheTierRule(t *testing.T) {
	if got := (Route{Role: RoleOrchestrator, Force: TierVolume}).Tier(); got != TierVolume {
		t.Errorf("forced orchestrator tier = %s", got)
	}
	if got := (Route{Role: RoleDev, Force: TierBrain}).Tier(); got != TierBrain {
		t.Errorf("forced worker tier = %s", got)
	}
}

// The shipped roster serves tier 2 with Sol on accounts 1-5 and Astra on 6-10.
func TestModelFamilyKeepsWorkersOnSolAndAstraForEscalations(t *testing.T) {
	p, err := Load("../../swarm/seats.yaml")
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()

	seen := map[string]bool{}
	for i := 0; ; i++ {
		lease, err := p.AcquireAccount(Route{TicketID: "w" + string(rune('a'+i)), Role: RoleDev, Force: TierBrain, Model: "sol"})
		if errors.Is(err, ErrNoAccountAvailable) {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(lease.Model, "sol") {
			t.Fatalf("a Sol route got model %q on %s", lease.Model, lease.Account.ID)
		}
		seen[lease.Account.ID] = true
		if i > 200 {
			t.Fatal("never ran out of Sol accounts")
		}
	}
	if len(seen) != 5 {
		t.Errorf("Sol work spread over %d accounts, want 5", len(seen))
	}

	// Sol is full, but an escalation still finds Astra.
	lease, err := p.AcquireAccount(Route{TicketID: "esc", Role: RoleDev, Force: TierBrain, Model: "astra"})
	if err != nil || !strings.Contains(lease.Model, "astra") {
		t.Fatalf("escalation lease = %+v, err = %v", lease, err)
	}
}

func TestProjectDailyBudgetIsACeiling(t *testing.T) {
	p := openAccounts(t, t.TempDir(), newClock())
	p.SetProjectDailyBudget("alpha", 0.05)

	spent := 0.0
	for i := 0; i < 1000; i++ {
		r, err := p.ReserveRun("agentrun_1", "alpha/T-1", TierBrain, 0.02, 0.01)
		if err != nil {
			var budget *BudgetError
			if !errors.As(err, &budget) || budget.Scope != "project" {
				t.Fatalf("refusal = %v, want the project scope", err)
			}
			break
		}
		cost, _ := r.SettleUSD(r.MaxCostUSD(), Usage{})
		spent += cost
	}
	if spent > 0.05+1e-9 || spent < 0.04 {
		t.Errorf("project alpha spent $%.4f, cap $0.05", spent)
	}

	// Another project, and a ticket with no project, are not affected.
	if _, err := p.ReserveRun("agentrun_1", "beta/T-1", TierBrain, 0.02, 0.01); err != nil {
		t.Errorf("project beta was refused: %v", err)
	}
	if _, err := p.ReserveRun("agentrun_1", "T-9", TierBrain, 0.02, 0.01); err != nil {
		t.Errorf("a ticket without a project was refused: %v", err)
	}

	// Removing the cap lets alpha spend again.
	p.SetProjectDailyBudget("alpha", 0)
	if _, err := p.ReserveRun("agentrun_1", "alpha/T-2", TierBrain, 0.02, 0.01); err != nil {
		t.Errorf("after removing the cap: %v", err)
	}
}
