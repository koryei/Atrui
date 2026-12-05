package notify

import (
	"context"
	"fmt"
	"io"
	"os"
	"strings"
	"sync"
	"time"
)

// consoleNotifier prints alerts as one line each and remembers them in memory.
// Nothing can answer a console alert yet, so PollReply stays empty, but the
// bookkeeping is the same a webhook notifier will need.
type consoleNotifier struct {
	mu      sync.Mutex
	out     io.Writer
	counter int
	alerts  map[string]Alert
	replies map[string]Reply
}

// New returns the Notifier selected by cfg.
func New(cfg Config) (Notifier, error) {
	switch cfg.Provider {
	case "", ProviderConsole:
		out := cfg.Out
		if out == nil {
			out = os.Stderr
		}
		return &consoleNotifier{out: out, alerts: map[string]Alert{}, replies: map[string]Reply{}}, nil
	case ProviderDiscord:
		return newDiscord(cfg)
	case ProviderTelegram:
		return newTelegram(cfg)
	default:
		return nil, fmt.Errorf("%w: %q", ErrUnknownProv, cfg.Provider)
	}
}

func (n *consoleNotifier) AlertHuman(ctx context.Context, alert Alert) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if err := validateAlert(alert); err != nil {
		return "", fmt.Errorf("%w: %v", ErrInvalidAlert, err)
	}

	n.mu.Lock()
	defer n.mu.Unlock()

	n.counter++
	id := fmt.Sprintf("alert-%d", n.counter)
	n.alerts[id] = alert

	subject := string(alert.Kind)
	if alert.TicketID != "" {
		subject += " " + alert.TicketID
	}
	fmt.Fprintf(n.out, "[atrui] ASK_HUMAN %s (%s): %s\n", id, subject, alert.Message)
	return id, nil
}

func (n *consoleNotifier) PollReply(ctx context.Context, alertID string) (*Reply, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	n.mu.Lock()
	defer n.mu.Unlock()

	if _, ok := n.alerts[alertID]; !ok {
		return nil, fmt.Errorf("%w: %q", ErrUnknownAlert, alertID)
	}
	if reply, ok := n.replies[alertID]; ok {
		return &reply, nil
	}
	return nil, nil
}

// deliverReply records a human's answer. Real providers will call this when a
// webhook message comes back.
func (n *consoleNotifier) deliverReply(alertID, text string) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.replies[alertID] = Reply{AlertID: alertID, Text: text, ReceivedAt: time.Now()}
}

func validateAlert(a Alert) error {
	if a.Kind != KindTicketFailed && a.Kind != KindMilestone && a.Kind != KindRunaway && a.Kind != KindWaste {
		return fmt.Errorf("unknown kind %q", a.Kind)
	}
	if strings.TrimSpace(a.Message) == "" {
		return fmt.Errorf("message is required")
	}
	return nil
}
