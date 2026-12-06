// Package notify is how the swarm asks a human for help. When a ticket fails
// three times, or a milestone is reached, the orchestrator sends an alert
// (AlertHuman) and later checks whether the human has answered (PollReply).
//
// Three notifiers exist: console (prints alerts, for trying things out),
// Discord and Telegram. The chat ones are two-way: a human answers by replying
// to the alert message, and PollReply picks that reply up.
//
// An alert ID contains the platform's own message ID (for example
// "telegram:-1001:57"), so replies can still be matched after the daemon
// restarts. Webhook addresses and bot tokens are secrets: pass them in through
// Config from environment variables and never write them in a committed file.
// They are also scrubbed from every error message this package returns.
//
// This file is the package's whole public surface. Start with New.
package notify

import (
	"context"
	"errors"
	"io"
	"net/http"
	"time"
)

// AlertKind says why a human is being asked.
type AlertKind string

// The reasons for an alert.
const (
	KindTicketFailed AlertKind = "ticket_failed" // a ticket failed too many times
	KindMilestone    AlertKind = "milestone"     // a group of tickets finished
	// KindRunaway means the safety limit stopped an agent run that used too
	// many turns or too much money. It is informational: nobody has to reply.
	KindRunaway AlertKind = "runaway_run"
	// KindWaste means a large share of what was spent recently bought nothing
	// that merged. It is informational: nobody has to reply.
	KindWaste AlertKind = "waste_alert"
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
	// no answer has arrived, so callers can simply try again later. A Discord
	// notifier without a bot token can only send, so it always returns (nil, nil).
	PollReply(ctx context.Context, alertID string) (*Reply, error)
}

// Provider selects where alerts go.
type Provider string

// The available providers.
const (
	ProviderConsole  Provider = "console"
	ProviderDiscord  Provider = "discord"
	ProviderTelegram Provider = "telegram"
)

// Config chooses and configures a notifier.
type Config struct {
	// Provider defaults to console when empty.
	Provider Provider
	// WebhookURL is the Discord webhook address (secret). Discord only.
	WebhookURL string
	// BotToken is the bot's secret token. Telegram: required, used for sending
	// and reading replies. Discord: optional, only needed to read replies.
	BotToken string
	// ChatID is the Telegram chat to message. Discord does not need it (the
	// webhook already knows its channel).
	ChatID string
	// Out is where the console provider prints. Defaults to standard error.
	Out io.Writer

	// HTTPClient and APIBase exist so tests can point the notifier at a fake
	// server. Leave them empty in real use.
	HTTPClient *http.Client
	APIBase    string
}

// Errors returned by a Notifier. Test for them with errors.Is.
var (
	ErrUnknownAlert = errors.New("unknown alert")
	ErrInvalidAlert = errors.New("invalid alert")
	ErrUnknownProv  = errors.New("unknown provider")
)

// LogSink writes a running log into a chat channel. Unlike a Notifier it asks
// nothing of anyone and never waits for an answer.
type LogSink interface {
	// Send posts one message. Content longer than MaxLogMessage characters is
	// cut. A failed send returns an error; the caller decides whether to retry.
	Send(ctx context.Context, content string) error
}

// MaxLogMessage is the longest message, in characters, one Send can carry
// (Discord's own limit).
const MaxLogMessage = 2000

// NewDiscordLog returns a LogSink for cfg.WebhookURL, a Discord webhook
// address. It is a secret, like the alert webhook, and the two may differ so
// that the log and the alerts go to different channels.
func NewDiscordLog(cfg Config) (LogSink, error) { return newDiscordLog(cfg) }
