// Package notify is how the swarm asks a human for help. When a ticket fails
// three times, or a milestone is reached, the orchestrator sends an alert
// (AlertHuman) and later checks whether the human has answered (PollReply).
//
// Discord and Telegram webhooks are planned; for now a console notifier prints
// alerts so the rest of the system can be built and tested.
//
// Webhook addresses are secrets: pass them in through Config from an
// environment variable, never write them in a file that is committed.
//
// This file is the package's whole public surface. Start with New.
package notify

import (
	"context"
	"errors"
	"io"
	"time"
)

// AlertKind says why a human is being asked.
type AlertKind string

// The reasons for an alert.
const (
	KindTicketFailed AlertKind = "ticket_failed" // a ticket failed too many times
	KindMilestone    AlertKind = "milestone"     // a group of tickets finished
)

// Alert is a request for human attention.
type Alert struct {
	Kind     AlertKind
	TicketID string // empty for milestones that span many tickets
	Message  string
}

// Reply is a human's answer to an alert.
type Reply struct {
	AlertID    string
	Text       string
	ReceivedAt time.Time
}

// Notifier sends alerts and collects answers. Safe for concurrent use.
type Notifier interface {
	// AlertHuman sends the alert and returns an ID to poll for the answer.
	AlertHuman(ctx context.Context, alert Alert) (alertID string, err error)

	// PollReply checks for an answer to an alert. It returns (nil, nil) while
	// no answer has arrived, so callers can simply try again later.
	PollReply(ctx context.Context, alertID string) (*Reply, error)
}

// Provider selects where alerts go.
type Provider string

// The available providers. Discord and Telegram are not built yet.
const (
	ProviderConsole  Provider = "console"
	ProviderDiscord  Provider = "discord"
	ProviderTelegram Provider = "telegram"
)

// Config chooses and configures a notifier.
type Config struct {
	// Provider defaults to console when empty.
	Provider Provider
	// WebhookURL is the Discord or Telegram address. It is a secret.
	WebhookURL string
	// Out is where the console provider prints. Defaults to standard error.
	Out io.Writer
}

// Errors returned by a Notifier. Test for them with errors.Is.
var (
	ErrUnknownAlert   = errors.New("unknown alert")
	ErrInvalidAlert   = errors.New("invalid alert")
	ErrUnknownProv    = errors.New("unknown provider")
	ErrNotImplemented = errors.New("not implemented yet")
)
