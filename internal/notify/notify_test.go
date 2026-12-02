package notify

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"
)

func newTestNotifier(t *testing.T) (*consoleNotifier, *bytes.Buffer) {
	t.Helper()
	var out bytes.Buffer
	n, err := New(Config{Out: &out})
	if err != nil {
		t.Fatal(err)
	}
	return n.(*consoleNotifier), &out
}

func TestAlertPrintsAndReturnsID(t *testing.T) {
	n, out := newTestNotifier(t)

	id, err := n.AlertHuman(context.Background(), Alert{Kind: KindTicketFailed, TicketID: "T-7", Message: "failed 3 times"})
	if err != nil {
		t.Fatal(err)
	}
	if id != "alert-1" {
		t.Errorf("id = %q, want alert-1", id)
	}
	for _, want := range []string{"ASK_HUMAN", "ticket_failed T-7", "failed 3 times"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("output %q is missing %q", out.String(), want)
		}
	}
}

func TestPollReplyIsEmptyUntilAnswered(t *testing.T) {
	n, _ := newTestNotifier(t)
	ctx := context.Background()
	id, _ := n.AlertHuman(ctx, Alert{Kind: KindMilestone, Message: "milestone reached"})

	if reply, err := n.PollReply(ctx, id); reply != nil || err != nil {
		t.Fatalf("before answer: reply %v, err %v; want nil, nil", reply, err)
	}
	n.deliverReply(id, "looks good, continue")

	reply, err := n.PollReply(ctx, id)
	if err != nil || reply == nil || reply.Text != "looks good, continue" {
		t.Errorf("after answer: reply %+v, err %v", reply, err)
	}
}

func TestPollReplyUnknownAlert(t *testing.T) {
	n, _ := newTestNotifier(t)
	if _, err := n.PollReply(context.Background(), "alert-99"); !errors.Is(err, ErrUnknownAlert) {
		t.Errorf("err = %v, want ErrUnknownAlert", err)
	}
}

func TestInvalidAlertsAreRejected(t *testing.T) {
	n, _ := newTestNotifier(t)
	for _, alert := range []Alert{
		{Kind: "gossip", Message: "hi"},
		{Kind: KindMilestone, Message: "   "},
	} {
		if _, err := n.AlertHuman(context.Background(), alert); !errors.Is(err, ErrInvalidAlert) {
			t.Errorf("alert %+v: err = %v, want ErrInvalidAlert", alert, err)
		}
	}
}

func TestProviderSelection(t *testing.T) {
	if _, err := New(Config{Provider: ProviderDiscord, WebhookURL: "x"}); !errors.Is(err, ErrNotImplemented) {
		t.Errorf("discord: err = %v, want ErrNotImplemented", err)
	}
	if _, err := New(Config{Provider: "carrier-pigeon"}); !errors.Is(err, ErrUnknownProv) {
		t.Errorf("unknown: err = %v, want ErrUnknownProv", err)
	}
}
