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
	if got := (Route{Role: RoleDev, Force: TierAstra}).Tier(); got != TierAstra {
		t.Errorf("forced astra tier = %s", got)
	}
}

// In the shipped roster every account serves Sol on tier 2 and Astra on tier 3,
// so an escalation finds the right model whatever the model hint says.
func TestShippedRosterServesEachTierWithItsOwnModel(t *testing.T) {
	p, err := Load("../../swarm/seats.yaml")
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()

	for _, c := range []struct {
		name  string
		route Route
		model string
	}{
		{"a normal first try", Route{TicketID: "a", Role: RoleDev}, "particle-1"},
		{"a complex ticket", Route{TicketID: "b", Role: RoleDev, Complex: true}, "sol"},
		{"a ticket on its second try", Route{TicketID: "c", Role: RoleDev, Retries: 1}, "sol"},
		{"a ticket on its third try", Route{TicketID: "d", Role: RoleDev, Retries: 2}, "astra"},
		{"a complex ticket in a moonshot project", Route{TicketID: "e", Role: RoleDev, Complex: true, Moonshot: true}, "astra"},
	} {
		lease, err := p.AcquireAccount(c.route)
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		if !strings.Contains(lease.Model, c.model) {
			t.Errorf("%s got model %q, want one containing %q", c.name, lease.Model, c.model)
		}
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
