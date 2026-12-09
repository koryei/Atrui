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
	// AllowedUserIDs lists who may steer the swarm by replying: Discord author
	// IDs or Telegram user IDs, as the platform prints them.
	//
	// An alert is answered with words that start and stop work ("cancel",
	// "retry"), so a reply from the wrong person is a command from the wrong
	// person. Leave this empty in a private chat with a bot, where the only
	// person who can reply is the owner; set it in a group or a shared server,
	// where anyone present could otherwise type "cancel" and be obeyed.
	AllowedUserIDs []string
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

// LogCard is one message in the running log. A chat client draws it as a card
// rather than as a wall of text: a title, the lines, a colour that says how
// the run is going, and a footer with the tally.
//
// Every field is optional. A card with only a description is a plain message
// with a coloured edge, which is what a quiet batch of lines becomes.
type LogCard struct {
	// Title is the heading: the project the lines are about, or what the card
	// is announcing.
	Title string
	// Description is the body: the lines themselves, one per row.
	Description string
	// Colour is the card's edge as #rrggbb. Empty means the brand's accent.
	Colour string
	// Fields are the short labelled facts under the lines.
	Fields []LogField
	// Footer is the quiet line at the bottom: the tally, the cost, the time.
	Footer string
	// At is when the card was made. Zero means now.
	At time.Time
}

// LogField is one labelled fact on a card, such as "Spent" and "$0.42".
type LogField struct {
	Name  string
	Value string
	// Inline puts the field beside its neighbours instead of on its own row.
	Inline bool
}

// LogSink writes a running log into a chat channel. Unlike a Notifier it asks
// nothing of anyone and never waits for an answer.
type LogSink interface {
	// Send posts one card. A description longer than MaxLogMessage characters
	// is cut. A failed send returns an error; the caller decides whether to
	// retry.
	Send(ctx context.Context, card LogCard) error
}

// MaxLogMessage is the longest description, in characters, one Send can carry.
// Discord allows more, but a card that long is a wall of text again.
const MaxLogMessage = 2000

// NewDiscordLog returns a LogSink for cfg.WebhookURL, a Discord webhook
// address. It is a secret, like the alert webhook, and the two may differ so
// that the log and the alerts go to different channels.
func NewDiscordLog(cfg Config) (LogSink, error) { return newDiscordLog(cfg) }
