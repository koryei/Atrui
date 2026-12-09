package notify

import (
	"context"
	"strings"
	"testing"
	"time"
)

// A card becomes an embed with a coloured edge, a title, the lines, the facts
// and a footer, which is what makes it read as a card rather than as a wall of
// text.
func TestACardBecomesAnEmbed(t *testing.T) {
	at := time.Date(2026, 12, 6, 14, 35, 0, 0, time.UTC)
	embed := discordEmbed(LogCard{
		Title:       "remy",
		Description: "✓ Committed “Add retries”",
		Colour:      ColourEmerald,
		Fields:      []LogField{{Name: "Spent", Value: "$0.42", Inline: true}},
		Footer:      "✓ 1 done",
		At:          at,
	})

	if got, _ := embed["title"].(string); got != "remy" {
		t.Errorf("title = %q", got)
	}
	if got, _ := embed["description"].(string); got != "✓ Committed “Add retries”" {
		t.Errorf("description = %q", got)
	}
	if got, _ := embed["color"].(int); got != 0x34C46F {
		t.Errorf("colour = %#x, want the accent green", got)
	}
	if got, _ := embed["timestamp"].(string); got != "2026-12-06T14:35:00.000Z" {
		t.Errorf("timestamp = %q", got)
	}
	footer, _ := embed["footer"].(map[string]any)
	if got, _ := footer["text"].(string); got != "✓ 1 done" {
		t.Errorf("footer = %q", got)
	}
	fields, _ := embed["fields"].([]any)
	if len(fields) != 1 {
		t.Fatalf("%d fields", len(fields))
	}
	field, _ := fields[0].(map[string]any)
	if field["name"] != "Spent" || field["value"] != "$0.42" || field["inline"] != true {
		t.Errorf("field = %v", field)
	}
}

// A card with nothing in it still produces a valid embed, because a quiet
// batch of lines is still worth posting.
func TestAnEmptyCardStillMakesAnEmbed(t *testing.T) {
	embed := discordEmbed(LogCard{})
	if _, ok := embed["color"]; !ok {
		t.Error("an empty card has no coloured edge")
	}
	if _, ok := embed["timestamp"]; !ok {
		t.Error("an empty card has no timestamp")
	}
	for _, key := range []string{"title", "description", "footer", "fields"} {
		if _, ok := embed[key]; ok {
			t.Errorf("an empty card carries %q", key)
		}
	}
}

// Discord rejects an embed that breaks its limits, so every part is cut to fit
// before it is sent.
func TestEveryPartIsCutToDiscordsLimits(t *testing.T) {
	embed := discordEmbed(LogCard{
		Title:       strings.Repeat("t", embedTitleMax+50),
		Description: strings.Repeat("d", embedDescriptionMax+50),
		Footer:      strings.Repeat("f", embedFooterMax+50),
		Fields: []LogField{{
			Name:  strings.Repeat("n", embedFieldNameMax+50),
			Value: strings.Repeat("v", embedFieldValueMax+50),
		}},
	})
	if got, _ := embed["title"].(string); len([]rune(got)) > embedTitleMax {
		t.Errorf("the title is %d characters", len([]rune(got)))
	}
	if got, _ := embed["description"].(string); len([]rune(got)) > embedDescriptionMax {
		t.Errorf("the description is %d characters", len([]rune(got)))
	}
	footer, _ := embed["footer"].(map[string]any)
	if got, _ := footer["text"].(string); len([]rune(got)) > embedFooterMax {
		t.Errorf("the footer is %d characters", len([]rune(got)))
	}
	fields, _ := embed["fields"].([]any)
	field, _ := fields[0].(map[string]any)
	if got, _ := field["name"].(string); len([]rune(got)) > embedFieldNameMax {
		t.Errorf("the field name is %d characters", len([]rune(got)))
	}
	if got, _ := field["value"].(string); len([]rune(got)) > embedFieldValueMax {
		t.Errorf("the field value is %d characters", len([]rune(got)))
	}
}

// Discord accepts at most twenty-five fields, so a card with more is cut
// rather than rejected.
func TestTooManyFieldsAreCut(t *testing.T) {
	fields := make([]LogField, embedFieldsMax+5)
	for i := range fields {
		fields[i] = LogField{Name: "n", Value: "v"}
	}
	embed := discordEmbed(LogCard{Fields: fields})
	got, _ := embed["fields"].([]any)
	if len(got) != embedFieldsMax {
		t.Errorf("%d fields survived, want %d", len(got), embedFieldsMax)
	}
}

// A field with no name or no value is dropped, because Discord rejects it and
// an empty label tells a reader nothing.
func TestEmptyFieldsAreDropped(t *testing.T) {
	embed := discordEmbed(LogCard{Fields: []LogField{
		{Name: "", Value: "v"},
		{Name: "n", Value: "  "},
		{Name: "Kept", Value: "yes"},
	}})
	got, _ := embed["fields"].([]any)
	if len(got) != 1 {
		t.Fatalf("%d fields survived, want one", len(got))
	}
	field, _ := got[0].(map[string]any)
	if field["name"] != "Kept" {
		t.Errorf("the wrong field survived: %v", field)
	}
}

// A colour that cannot be read becomes the brand's accent rather than nothing,
// because a card with no edge looks like an error.
func TestABadColourBecomesTheAccent(t *testing.T) {
	accent := 0x34C46F
	for _, hex := range []string{"", "not-a-colour", "#12345", "#zzzzzz"} {
		if got := discordColour(hex); got != accent {
			t.Errorf("discordColour(%q) = %#x, want the accent green", hex, got)
		}
	}
	if got := discordColour("#F4736F"); got != 0xF4736F {
		t.Errorf("discordColour(alert) = %#x", got)
	}
	if got := discordColour("34C46F"); got != 0x34C46F {
		t.Errorf("a colour without the hash = %#x", got)
	}
}

// The alert card puts the reason in the title, the detail in the body and what
// to do next in its own field, so the instruction is not lost in a paragraph.
func TestTheAlertCardSeparatesTheReasonFromTheInstruction(t *testing.T) {
	card := alertCard(Alert{Kind: KindTicketFailed, TicketID: "T-7", Message: "failed 3 times: tests are red"})
	if card.Title != "✗ A ticket needs your help" {
		t.Errorf("title = %q", card.Title)
	}
	if card.Description != "failed 3 times: tests are red" {
		t.Errorf("description = %q", card.Description)
	}
	if card.Colour != ColourAlert {
		t.Errorf("colour = %q, want the alert red", card.Colour)
	}
	var names []string
	for _, field := range card.Fields {
		names = append(names, field.Name)
	}
	if strings.Join(names, ",") != "Ticket,What to do" {
		t.Errorf("fields = %v", names)
	}
}

// Only a stuck ticket asks for an answer, so only that alert carries the
// instruction. A milestone is news, not a question.
func TestOnlyAStuckTicketAsksForAnAnswer(t *testing.T) {
	card := alertCard(Alert{Kind: KindMilestone, Message: "everything on the list is done"})
	for _, field := range card.Fields {
		if field.Name == "What to do" {
			t.Error("a milestone asked for an answer")
		}
	}
	if card.Colour != ColourAccent {
		t.Errorf("a milestone is edged %q, want the accent green", card.Colour)
	}
}

// An alert wears the same mark the running log uses for the same news, so a
// channel that carries both reads as one program rather than two.
func TestAnAlertWearsTheLogsOwnMarks(t *testing.T) {
	cases := []struct {
		kind   AlertKind
		symbol string
		footer string
	}{
		{KindTicketFailed, "✗ ", "Atrui is waiting on you."},
		{KindMilestone, "✓ ", "Nothing to do."},
		{KindRunaway, "⚠ ", "Atrui stopped itself to protect your budget."},
		{KindWaste, "⚠ ", "Worth a look."},
	}
	for _, c := range cases {
		card := alertCard(Alert{Kind: c.kind, Message: "something happened"})
		if !strings.HasPrefix(card.Title, c.symbol) {
			t.Errorf("%v is titled %q, want it to start with %q", c.kind, card.Title, c.symbol)
		}
		if card.Footer != c.footer {
			t.Errorf("%v says %q under it, want %q", c.kind, card.Footer, c.footer)
		}
	}
}

// A card has to arrive visible. Discord's SUPPRESS_EMBEDS flag (4) hides every
// embed on the message, including the one the webhook itself sends, so a
// message carrying it arrives blank: the name, the time, and nothing else.
// The log sends no plain text, so there is no link for a preview to attach to
// and the flag buys nothing.
func TestTheLogNeverAsksDiscordToHideItsOwnCard(t *testing.T) {
	fake := newFakeChat(t, map[string]string{"POST /hook": `{}`})
	sink, err := newDiscordLog(Config{WebhookURL: fake.server.URL + "/hook"})
	if err != nil {
		t.Fatal(err)
	}
	if err := sink.Send(context.Background(), LogCard{Title: "remy", Description: "✓ Committed “Add retries”"}); err != nil {
		t.Fatal(err)
	}
	if flags, ok := fake.lastBody["flags"]; ok {
		t.Errorf("the log sets flags = %v; Discord hides the card whenever SUPPRESS_EMBEDS is set", flags)
	}
	embeds, _ := fake.lastBody["embeds"].([]any)
	if len(embeds) != 1 {
		t.Fatalf("%d embeds in the body", len(embeds))
	}
	embed, _ := embeds[0].(map[string]any)
	if embed["title"] != "remy" {
		t.Errorf("the card lost its title: %v", embed)
	}
}

// The message already shows the webhook's name above the card, so an author
// block would print "Atrui" twice in a row.
func TestTheCardDoesNotRepeatTheWebhookName(t *testing.T) {
	embed := discordEmbed(LogCard{Title: "remy · working"})
	if author, ok := embed["author"]; ok {
		t.Errorf("the card carries an author block: %v", author)
	}
}

// Discord documents the embed timestamp as yyyy-mm-ddThh:mm:ss.msZ. Discord
// itself accepts a time without milliseconds, but stricter validators do not:
// Discohook rejects such a card as "must be date in ISO 8601 format". The
// milliseconds are always written, and the zone is always Z.
func TestTheTimestampIsInDiscordsDocumentedShape(t *testing.T) {
	at := time.Date(2026, 12, 6, 14, 35, 0, 0, time.UTC)
	embed := discordEmbed(LogCard{Title: "remy", At: at})
	got, _ := embed["timestamp"].(string)
	if got != "2026-12-06T14:35:00.000Z" {
		t.Fatalf("timestamp = %q, want 2026-12-06T14:35:00.000Z", got)
	}
	if _, err := time.Parse(time.RFC3339, got); err != nil {
		t.Errorf("the timestamp does not parse as RFC 3339: %v", err)
	}
	// A time in another zone is converted, so the trailing Z is always true.
	elsewhere := time.Date(2026, 12, 6, 9, 35, 0, 0, time.FixedZone("EST", -5*60*60))
	if got, _ := discordEmbed(LogCard{At: elsewhere})["timestamp"].(string); got != "2026-12-06T14:35:00.000Z" {
		t.Errorf("a non-UTC time became %q, want the same moment in UTC", got)
	}
}
