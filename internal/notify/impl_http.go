package notify

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// requestTimeout bounds one call to Discord or Telegram so a stuck network
// can never freeze the daemon.
const requestTimeout = 15 * time.Second

// allowedSet turns a configured list of people into a lookup. An empty list
// stays empty, which means "no allowlist": the chat is private and whoever can
// post in it is the owner.
func allowedSet(ids []string) map[string]bool {
	var set map[string]bool
	for _, id := range ids {
		if id = strings.TrimSpace(id); id != "" {
			if set == nil {
				set = map[string]bool{}
			}
			set[id] = true
		}
	}
	return set
}

// allowedNumbers is allowedSet for Telegram, whose user IDs are numbers. An
// entry that is not a number is skipped rather than failing the whole notifier:
// a typo in one ID must not stop alerts from being sent.
func allowedNumbers(ids []string) map[int64]bool {
	var set map[int64]bool
	for _, id := range ids {
		n, err := strconv.ParseInt(strings.TrimSpace(id), 10, 64)
		if err != nil {
			continue
		}
		if set == nil {
			set = map[int64]bool{}
		}
		set[n] = true
	}
	return set
}

// maxResponseBytes caps how much of a reply is read into memory.
const maxResponseBytes = 1 << 20

func httpClient(cfg Config) *http.Client {
	if cfg.HTTPClient != nil {
		return cfg.HTTPClient
	}
	return &http.Client{Timeout: requestTimeout}
}

// callJSON sends a request (with an optional JSON body) and decodes a JSON
// answer into out. A non-2xx answer becomes an error that names the status and
// the start of the body. Everything that could contain the secret address or
// token is scrubbed from errors (see scrub).
func callJSON(ctx context.Context, client *http.Client, method, address string, headers map[string]string, body, out any) error {
	var payload io.Reader
	if body != nil {
		data, err := json.Marshal(body)
		if err != nil {
			return fmt.Errorf("encode request: %w", err)
		}
		payload = bytes.NewReader(data)
	}
	req, err := http.NewRequestWithContext(ctx, method, address, payload)
	if err != nil {
		return scrub(err)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}

	resp, err := client.Do(req)
	if err != nil {
		return scrub(err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes))
	if err != nil {
		return fmt.Errorf("read response: %w", err)
	}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return fmt.Errorf("HTTP %d: %s", resp.StatusCode, truncate(strings.TrimSpace(string(data)), 200))
	}
	if out == nil {
		return nil
	}
	if err := json.Unmarshal(data, out); err != nil {
		return fmt.Errorf("decode response: %w", err)
	}
	return nil
}

// scrub removes the request address from a network error. Go's own errors
// quote the full URL, and for Discord and Telegram the URL contains the secret
// (the webhook token or the bot token), which must never reach a log.
func scrub(err error) error {
	var urlErr *url.Error
	if errors.As(err, &urlErr) {
		return fmt.Errorf("%s request failed: %w", urlErr.Op, urlErr.Err)
	}
	return err
}

// truncate shortens text to at most max characters (not bytes), marking the cut.
func truncate(s string, max int) string {
	if utf8.RuneCountInString(s) <= max {
		return s
	}
	runes := []rune(s)
	return string(runes[:max-1]) + "…"
}

// alertTitle is the one line that says why a person is being asked. It is
// shared by the plain text and the card so the two can never drift apart.
func alertTitle(kind AlertKind) string {
	return map[AlertKind]string{
		KindTicketFailed: "A ticket needs your help",
		KindMilestone:    "Milestone reached",
		KindRunaway:      "A run was stopped by the safety limit",
		KindWaste:        "Money is going on work that does not merge",
	}[kind]
}

// alertColour is the card's edge: the alert red when someone has to act, the
// accent green when something finished, grey when it is only worth knowing.
func alertColour(kind AlertKind) string {
	switch kind {
	case KindTicketFailed:
		return ColourAlert
	case KindMilestone:
		return ColourAccent
	}
	return ColourNeutral
}

// alertText is the message people see in the chat, for the providers that
// send plain text.
func alertText(a Alert) string {
	title := alertTitle(a.Kind)
	if a.TicketID != "" {
		title += " (" + a.TicketID + ")"
	}
	text := "Atrui: " + title + "\n\n" + a.Message
	if a.Kind == KindTicketFailed {
		text += "\n\n" + retryHint
	}
	return text
}

// retryHint is what a person can do about a stuck ticket. It is one sentence
// in one place, because it is the only instruction the alert gives.
const retryHint = `Reply to this message with "retry" to try again, or anything else to leave it blocked.`

// alertSymbol is the mark in front of an alert's title. It is the same four
// the running log uses, so an alert reads as part of the same channel rather
// than as a different program interrupting it.
func alertSymbol(kind AlertKind) string {
	switch kind {
	case KindTicketFailed:
		return "✗ "
	case KindMilestone:
		return "✓ "
	}
	return "⚠ "
}

// alertFooter is the quiet line under an alert: what, if anything, the reader
// is expected to do about it. It is the difference between a message that
// asks for something and one that only tells you.
func alertFooter(kind AlertKind) string {
	switch kind {
	case KindTicketFailed:
		return "Atrui is waiting on you."
	case KindMilestone:
		return "Nothing to do."
	case KindRunaway:
		return "Atrui stopped itself to protect your budget."
	}
	return "Worth a look."
}

// alertCard is the alert laid out as a card: the reason as the title, the
// detail as the body, and what to do next in its own field so it is not lost
// in a paragraph.
func alertCard(a Alert) LogCard {
	card := LogCard{
		Title:       alertSymbol(a.Kind) + alertTitle(a.Kind),
		Description: a.Message,
		Colour:      alertColour(a.Kind),
		Footer:      alertFooter(a.Kind),
		At:          time.Now(),
	}
	if a.TicketID != "" {
		card.Fields = append(card.Fields, LogField{Name: "Ticket", Value: "`" + a.TicketID + "`", Inline: true})
	}
	if a.Kind == KindTicketFailed {
		card.Fields = append(card.Fields, LogField{Name: "What to do", Value: retryHint})
	}
	return card
}
