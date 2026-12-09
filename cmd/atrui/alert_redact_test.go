package main

import (
	"strings"
	"testing"

	"github.com/koryei/atrui/internal/blackboard"
	"github.com/koryei/atrui/internal/notify"
)

// A blocked ticket's alert quotes the error the run ended with. That text comes
// from a provider, a shell or a proxy, and any of them can quote a token back.
// The alert is posted in a chat channel and kept there, so the value must not
// survive the trip.
func TestAFailureAlertNeverQuotesASecret(t *testing.T) {
	notifier := &fakeNotifier{}
	o := &orchestrator{notifier: notifier, replies: replyTracker{pending: map[string]string{}}}
	ticket := blackboard.Ticket{ID: "T-1", Title: "Add sign-in"}
	lastError := `401 from the provider: {"error":"bad key sk-` + strings.Repeat("a1b2c3d4", 5) + `"}`

	o.askHumanAboutFailure(ticket, 3, lastError)

	alerts := notifier.alertsOf(notify.KindTicketFailed)
	if len(alerts) == 0 {
		t.Fatal("no alert was sent")
	}
	message := alerts[0].Message
	if strings.Contains(message, "a1b2c3d4a1b2c3d4") {
		t.Fatalf("the key was posted in the alert: %s", message)
	}
	// The rest of the sentence has to survive: an alert nobody can read is no
	// better than no alert.
	for _, want := range []string{"Add sign-in", "3 times", "401 from the provider"} {
		if !strings.Contains(message, want) {
			t.Errorf("the alert lost %q: %s", want, message)
		}
	}
}
