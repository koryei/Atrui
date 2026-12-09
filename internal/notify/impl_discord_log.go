package notify

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// The brand's colours, as the hex the cards are edged in. There is one accent,
// a green, for anything active, good or done; grey is neutral; the alert red is
// only for what needs a person. They are the same colours the terminal screen
// uses.
//
// The older names are kept because callers outside this package still ask for
// them by name: amber (work in progress) and cyan (a handoff) are both active
// work, so in a one-accent palette they are the same green as done.
const (
	ColourAccent  = "#34C46F"
	ColourAlert   = "#F4736F"
	ColourNeutral = "#A6B0A8"

	ColourAmber   = ColourAccent
	ColourEmerald = ColourAccent
	ColourCyan    = ColourAccent
	ColourCrimson = ColourAlert
)

// Discord's own limits on one embed. A card that breaks one is rejected
// outright, so every part is cut to fit before it is sent.
const (
	embedTitleMax       = 256
	embedDescriptionMax = 4096
	embedFieldNameMax   = 256
	embedFieldValueMax  = 1024
	embedFooterMax      = 2048
	embedFieldsMax      = 25
)

type discordLog struct {
	webhook string
	client  *http.Client
}

func newDiscordLog(cfg Config) (LogSink, error) {
	u, err := url.Parse(cfg.WebhookURL)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" {
		return nil, errors.New("discord: the log webhook must be a full webhook address")
	}
	return &discordLog{webhook: cfg.WebhookURL, client: httpClient(cfg)}, nil
}

// Send posts one card as a Discord embed: a coloured edge, a title, the lines,
// any labelled facts, and a footer with the tally.
//
// The body carries no "flags". Discord's SUPPRESS_EMBEDS flag hides every
// embed on the message, including the card the webhook itself sends, so a
// message carrying it arrives blank: the name, the time, and nothing else.
// The log sends no plain text, so there is no link for a preview to attach to
// and the flag would buy nothing even if it were harmless.
func (l *discordLog) Send(ctx context.Context, card LogCard) error {
	body := map[string]any{
		"username": "Atrui",
		"embeds":   []any{discordEmbed(card)},
		// No pings: task titles and test output must never notify a server.
		"allowed_mentions": map[string]any{"parse": []string{}},
	}
	if err := callJSON(ctx, l.client, http.MethodPost, l.webhook, nil, body, nil); err != nil {
		return fmt.Errorf("discord: send log: %w", err)
	}
	return nil
}

// discordEmbed turns a card into the shape Discord draws. It is shared by the
// running log and by the alerts, so a message about a stuck task looks like
// the rest of the channel rather than like a different program.
//
// There is no "author" block. The message already carries the webhook's own
// name above the card, so an author would print "Atrui" twice in a row.
func discordEmbed(card LogCard) map[string]any {
	embed := map[string]any{
		"color": discordColour(card.Colour),
	}
	if title := strings.TrimSpace(card.Title); title != "" {
		embed["title"] = truncate(title, embedTitleMax)
	}
	if body := strings.TrimSpace(card.Description); body != "" {
		embed["description"] = truncate(body, min(embedDescriptionMax, MaxLogMessage))
	}
	if footer := strings.TrimSpace(card.Footer); footer != "" {
		embed["footer"] = map[string]any{"text": truncate(footer, embedFooterMax)}
	}
	if fields := discordFields(card.Fields); len(fields) > 0 {
		embed["fields"] = fields
	}
	// A timestamp is what makes a card read as a moment rather than as a
	// message: Discord shows it in the reader's own time zone.
	//
	// The milliseconds are not decoration. Discord documents the field as
	// yyyy-mm-ddThh:mm:ss.msZ, and while Discord itself is lenient enough to
	// accept a time without them, stricter validators are not: pasting a card
	// into Discohook without them is rejected as "must be date in ISO 8601
	// format". Writing the documented shape costs nothing and keeps the card
	// usable in the tools people check it with.
	at := card.At
	if at.IsZero() {
		at = time.Now()
	}
	embed["timestamp"] = at.UTC().Format(discordTimestamp)
	return embed
}

// discordTimestamp is Discord's documented embed timestamp shape, with the
// milliseconds always present and the zone always Z (the time is converted to
// UTC before it is written).
const discordTimestamp = "2006-01-02T15:04:05.000Z"

// discordFields turns the card's facts into Discord's field shape, dropping
// any that are empty and stopping at the number Discord accepts.
func discordFields(fields []LogField) []any {
	out := make([]any, 0, len(fields))
	for _, field := range fields {
		name, value := strings.TrimSpace(field.Name), strings.TrimSpace(field.Value)
		if name == "" || value == "" {
			continue
		}
		if len(out) == embedFieldsMax {
			break
		}
		out = append(out, map[string]any{
			"name":   truncate(name, embedFieldNameMax),
			"value":  truncate(value, embedFieldValueMax),
			"inline": field.Inline,
		})
	}
	return out
}

// discordColour turns "#34C46F" into the number Discord wants. A colour that
// cannot be read becomes the brand's accent rather than nothing, because a card
// with no edge looks like an error.
func discordColour(hex string) int {
	hex = strings.TrimPrefix(strings.TrimSpace(hex), "#")
	if len(hex) != 6 {
		hex = strings.TrimPrefix(ColourAccent, "#")
	}
	value, err := strconv.ParseUint(hex, 16, 32)
	if err != nil {
		value, _ = strconv.ParseUint(strings.TrimPrefix(ColourAccent, "#"), 16, 32)
	}
	return int(value)
}
