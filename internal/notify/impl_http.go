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
	"strings"
	"time"
	"unicode/utf8"
)

// requestTimeout bounds one call to Discord or Telegram so a stuck network
// can never freeze the daemon.
const requestTimeout = 15 * time.Second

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

// alertText is the message people see in the chat.
func alertText(a Alert) string {
	title := map[AlertKind]string{
		KindTicketFailed: "A ticket needs your help",
		KindMilestone:    "Milestone reached",
		KindRunaway:      "A run was stopped by the safety limit",
		KindWaste:        "Money is going on work that does not merge",
	}[a.Kind]
	if a.TicketID != "" {
		title += " (" + a.TicketID + ")"
	}
	text := "Atrui: " + title + "\n\n" + a.Message
	if a.Kind == KindTicketFailed {
		text += "\n\nReply to this message with \"retry\" to try again, or anything else to leave it blocked."
	}
	return text
}
