package main

import (
	"strings"
	"testing"

	"github.com/koryei/atrui/internal/blackboard"
	"github.com/koryei/atrui/internal/harness"
)

const refusal = "AgentRun finished the ticket: 0 file(s) written. I couldn't verify a live delivery from a real outside service."

// webhookGoal is the Remy case: a goal with one task an agent refuses.
func webhookGoal(t *testing.T) *swarmFixture {
	t.Helper()
	tk := scopedTicket("T-1")
	tk.Thread = "g1"
	tk.Title = "Deliver webhooks"
	f := newAccountSwarm(t, tk)
	f.o.repo = f.repo
	must(t, newGoalLog(f.repo).append(goalRecord{ID: "g1", Title: "Finish V1", State: goalPlanned}))
	f.agent.act = func(int, harness.Request) (harness.Result, error) {
		return harness.Result{Success: true, Summary: refusal}, nil
	}
	return f
}

func TestAStoppedTaskGetsOneRescueThatSplitsItIntoWhatCanBeTested(t *testing.T) {
	f := webhookGoal(t)
	f.agent.ask = func(harness.Question) (harness.Answer, error) {
		return harness.Answer{Text: "OBSTACLE: It needs a real outside service that a sandbox cannot reach.\n" +
			"NEW_TICKET: Write the webhook sender and test it against a local fake | src/webhooks.ts,src/webhooks.test.ts\n" +
			"NEW_TICKET: A second one that must be dropped | src/other.ts\n" +
			"PERSON_CHECK: Send one real webhook from the outside service and confirm it arrives"}, nil
	}
	f.run()

	if len(f.agent.questions) != 1 {
		t.Fatalf("asked %d questions, want exactly one rescue", len(f.agent.questions))
	}
	q := f.agent.questions[0]
	if q.MaxCostUSD != rescueCapUSD || q.MaxAnswerTokens != rescueMaxTokens {
		t.Errorf("rescue limits = $%v / %d tokens, want $%v / %d", q.MaxCostUSD, q.MaxAnswerTokens, rescueCapUSD, rescueMaxTokens)
	}
	if !strings.Contains(q.Model, "brain") {
		t.Errorf("rescue went to model %q, want the strong tier", q.Model)
	}
	if !strings.Contains(q.Text, "Deliver webhooks") || !strings.Contains(q.Text, "live delivery") {
		t.Errorf("the question lacks the task or the agent's words: %q", q.Text)
	}

	blocked := f.ticket("T-1")
	if blocked.Status != blackboard.StatusBlocked || blocked.Attempts != 1 {
		t.Errorf("original is %s after %d tries, want blocked after 1", blocked.Status, blocked.Attempts)
	}
	if !strings.Contains(blocked.Note, rescueMark) || !strings.Contains(blocked.Note, "real outside service") {
		t.Errorf("note = %q", blocked.Note)
	}
	var replacements []blackboard.Ticket
	for _, tk := range f.o.ticketList() {
		if strings.HasPrefix(tk.ID, rescueTicketPrefix) {
			replacements = append(replacements, tk)
		}
	}
	if len(replacements) != 1 || replacements[0].Thread != "g1" || replacements[0].AcceptanceCmd != blocked.AcceptanceCmd {
		t.Fatalf("replacements = %+v, want exactly one, in the same goal, with the same gate", replacements)
	}
	goals, _ := newGoalLog(f.repo).list()
	if len(goals) != 1 || len(goals[0].Checks) != 1 || !strings.Contains(goals[0].Checks[0], "real webhook") {
		t.Errorf("goal checks = %+v", goals)
	}
	found := false
	for _, a := range f.notifier.alerts {
		found = found || strings.Contains(a.Message, "What Atrui found")
	}
	if !found {
		t.Errorf("the alert should carry the diagnosis: %+v", f.notifier.alerts)
	}
}

func TestATaskIsRescuedOnlyOnce(t *testing.T) {
	f := webhookGoal(t)
	f.agent.ask = func(harness.Question) (harness.Answer, error) {
		return harness.Answer{Text: "OBSTACLE: Needs a real service."}, nil
	}
	f.run()
	r := &ticketRun{o: f.o, ticket: f.ticket("T-1")}

	if got := r.rescue(t.Context(), "stopped"); got != "" {
		t.Errorf("a second rescue ran: %q", got)
	}
	if len(f.agent.questions) != 1 {
		t.Errorf("asked %d questions, want 1", len(f.agent.questions))
	}
}

func TestARescueTaskIsNeverRescuedItself(t *testing.T) {
	f := webhookGoal(t)
	f.agent.ask = func(harness.Question) (harness.Answer, error) {
		return harness.Answer{Text: "OBSTACLE: x"}, nil
	}
	r := &ticketRun{o: f.o, ticket: blackboard.Ticket{ID: rescueTicketPrefix + "T-1-1"}}
	if got := r.rescue(t.Context(), "stopped"); got != "" || len(f.agent.questions) != 0 {
		t.Errorf("rescued a rescue: %q (%d questions)", got, len(f.agent.questions))
	}
}

// If the question cannot be asked, the task is still blocked and the person is
// still told; the rescue is a bonus, never a requirement.
func TestAFailedRescueStillBlocksAndAlerts(t *testing.T) {
	f := webhookGoal(t) // the fake refuses questions by default
	f.run()

	if got := f.ticket("T-1"); got.Status != blackboard.StatusBlocked || strings.Contains(got.Note, rescueMark) {
		t.Errorf("ticket is %s with note %q", got.Status, got.Note)
	}
	if len(f.notifier.alerts) == 0 {
		t.Error("a person should be told")
	}
}

func TestOnlyTheFirstNewTicketLineIsKept(t *testing.T) {
	got := limitTickets("a\nNEW_TICKET: one | x\nNEW_TICKET: two | y\nb", 1)
	if strings.Contains(got, "two") || !strings.Contains(got, "one") || !strings.Contains(got, "b") {
		t.Errorf("got %q", got)
	}
	if limitTickets("NEW_TICKET: one | x\nNEW_TICKET: two | y", 0) != "NEW_TICKET: one | x\nNEW_TICKET: two | y" {
		t.Error("zero means no limit")
	}
}
