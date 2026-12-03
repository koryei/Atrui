package notify

import (
	"context"
	"strings"
	"testing"
)

func TestRunawayAlertIsAcceptedAndNeedsNoReply(t *testing.T) {
	n, out := newTestNotifier(t)

	id, err := n.AlertHuman(context.Background(), Alert{Kind: KindRunaway, TicketID: "T-9", Message: "used 12 turns"})
	if err != nil || id == "" {
		t.Fatalf("id %q, err %v", id, err)
	}
	if !strings.Contains(out.String(), "runaway_run T-9") {
		t.Errorf("console output = %q", out.String())
	}

	text := alertText(Alert{Kind: KindRunaway, TicketID: "T-9", Message: "used 12 turns"})
	if !strings.Contains(text, "stopped by the safety limit") || !strings.Contains(text, "T-9") {
		t.Errorf("chat text = %q", text)
	}
	if strings.Contains(text, "retry") {
		t.Errorf("a runaway alert is informational and must not ask for a reply: %q", text)
	}
}
