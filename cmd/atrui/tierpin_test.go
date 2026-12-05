package main

import (
	"testing"

	"github.com/koryei/atrui/internal/blackboard"
	"github.com/koryei/atrui/internal/pool"
)

func TestTierNamesAreForgivingAboutHowTheyAreWritten(t *testing.T) {
	for name, want := range map[string]pool.Tier{
		"astra": pool.TierAstra, "Tier3_Astra": pool.TierAstra, "3": pool.TierAstra,
		"sol": pool.TierBrain, "brain": pool.TierBrain, "particle": pool.TierVolume, " 1 ": pool.TierVolume,
	} {
		if got, ok := parseTier(name); !ok || got != want {
			t.Errorf("parseTier(%q) = %q, %v; want %q", name, got, ok, want)
		}
	}
	if _, ok := parseTier("gpt-9"); ok {
		t.Error("an unknown name was accepted")
	}
}

func TestAGoalCanAskForATierInItsOwnWords(t *testing.T) {
	text, tier := extractGoalTier("Add rigid body physics tier:astra to the world @SPEC.md")
	if tier != pool.TierAstra || text != "Add rigid body physics to the world @SPEC.md" {
		t.Errorf("text = %q, tier = %q", text, tier)
	}
	if text, tier := extractGoalTier("Explain tier:banana to me"); tier != "" || text != "Explain tier:banana to me" {
		t.Errorf("a mark that names no tier must be left alone: %q, %q", text, tier)
	}
	if text, tier := extractGoalTier("tier=sol Tidy the readme"); tier != pool.TierBrain || text != "Tidy the readme" {
		t.Errorf("text = %q, tier = %q", text, tier)
	}
}

func tierProject(t *testing.T) *swarmFixture {
	t.Helper()
	f := newAccountSwarm(t)
	f.o.repo = f.repo
	write(t, f.repo, ".atrui/tiers", "# the maths is where mistakes cost most\nastra: graphics, physics, shader, engine\nsol = auth\nnonsense line\nbanana: x\n")
	return f
}

func TestAProjectPinsItsHardWorkToAStrongerModelAndKeepsBoilerplateCheap(t *testing.T) {
	f := tierProject(t)
	cases := []struct {
		name string
		t    blackboard.Ticket
		want pool.Tier
	}{
		{"a title with a word", blackboard.Ticket{Title: "Write the water shader", Role: "dev"}, pool.TierAstra},
		{"a plural", blackboard.Ticket{Title: "Tune shaders", Role: "dev"}, pool.TierAstra},
		{"a folder in the file scope", blackboard.Ticket{Title: "Add gravity", FileScope: []string{"src/physics/gravity.rs"}}, pool.TierAstra},
		{"a middle rule", blackboard.Ticket{Title: "Check the auth token"}, pool.TierBrain},
		{"the strongest rule wins", blackboard.Ticket{Title: "Auth for the engine"}, pool.TierAstra},
		{"boilerplate", blackboard.Ticket{Title: "Wire the settings button", FileScope: []string{"src/ui/settings.rs"}}, pool.TierVolume},
		{"part of a word is not a word", blackboard.Ticket{Title: "Engineering notes"}, pool.TierVolume},
	}
	for _, c := range cases {
		if got := f.o.routeFor(c.t).Tier(); got != c.want {
			t.Errorf("%s: runs on %s, want %s", c.name, got, c.want)
		}
	}
}

func TestAGoalsTierAppliesToAllItsTasksAndRaisesThinkingToo(t *testing.T) {
	f := newAccountSwarm(t)
	f.o.repo = f.repo
	f.o.cfg.Tiered = true
	pinned := blackboard.Ticket{Title: "Wire the button", Tier: "tier3_astra"}
	if got := f.o.routeFor(pinned).Tier(); got != pool.TierAstra {
		t.Errorf("a pinned task runs on %s", got)
	}
	if got := f.o.reasoningFor(pinned); got != "high" {
		t.Errorf("reasoning = %q, want high for the strongest model", got)
	}
	if got := f.o.reasoningFor(blackboard.Ticket{Title: "Wire the button"}); got != "medium" {
		t.Errorf("an ordinary task thinks %q", got)
	}
}

func TestWithoutARulesFileNothingChanges(t *testing.T) {
	f := newAccountSwarm(t)
	f.o.repo = f.repo
	if got := f.o.routeFor(blackboard.Ticket{Title: "Physics engine"}).Tier(); got != pool.TierVolume {
		t.Errorf("tier = %s", got)
	}
}

func TestAnOpenGoalCarriesItsTierIntoLaterWaves(t *testing.T) {
	f := loopGoal(t, "Add the product list")
	must(t, newGoalLog(f.repo).append(goalRecord{
		ID: "g1", Title: "Build a shop", Text: "Build a shop", State: goalPlanned, Tasks: 1, Wave: 1, Phase: phaseBuilding, Tier: "tier3_astra",
	}))
	rec, _ := newGoalLog(f.repo).find("g1")

	f.o.queueWave(rec, f.o.threadTickets("g1"), []blackboard.Ticket{{Title: "Wire the cart", FileScope: []string{"cart.go"}}}, ticketDefaults{}, "the audit found gaps")

	next := ticketsOfWave(f, 2)
	if len(next) != 1 || next[0].Tier != "tier3_astra" {
		t.Fatalf("wave 2 = %+v, want the goal's tier on its task", next)
	}
}
