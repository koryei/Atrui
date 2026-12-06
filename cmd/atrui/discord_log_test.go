package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/koryei/atrui/internal/bus"
	"github.com/koryei/atrui/internal/notify"
)

// embedOf reads the one embed out of a posted body, so a test can look at what
// Discord would actually draw.
func embedOf(t *testing.T, post map[string]any) map[string]any {
	t.Helper()
	embeds, ok := post["embeds"].([]any)
	if !ok || len(embeds) != 1 {
		t.Fatalf("the post carries %v embeds, want one", post["embeds"])
	}
	embed, ok := embeds[0].(map[string]any)
	if !ok {
		t.Fatalf("the embed is %T", embeds[0])
	}
	return embed
}

// fieldOf reads one labelled fact off an embed.
func fieldOf(embed map[string]any, name string) string {
	fields, _ := embed["fields"].([]any)
	for _, raw := range fields {
		field, ok := raw.(map[string]any)
		if !ok || field["name"] != name {
			continue
		}
		value, _ := field["value"].(string)
		return value
	}
	return ""
}

// A run's events reach the webhook as cards: a title, the lines, a coloured
// edge and a footer that counts, without pings and without anything that looks
// like a key.
func TestDiscordLogPostsTheRunToTheWebhook(t *testing.T) {
	var mu sync.Mutex
	var posts []map[string]any
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		mu.Lock()
		posts = append(posts, body)
		mu.Unlock()
		w.WriteHeader(http.StatusNoContent)
	}))
	defer server.Close()
	events, err := bus.Open(":memory:")
	must(t, err)
	defer events.Close()

	var out strings.Builder
	stop := startDiscordLog(server.URL, &fleet{runs: []*projectRun{}}, events, &out, io.Discard)
	key := "ar_live_0123456789abcdefghijklmnopqrstuv"
	for _, ev := range []bus.Event{
		{Type: bus.EventTicketStarted, Project: "remy", Ticket: "T-1", Message: "Add retries"},
		{Type: bus.EventTicketMerged, Project: "remy", Ticket: "T-1", Message: "Add retries", Data: map[string]any{"tested": true}},
		{Type: bus.EventTicketFailed, Project: "remy", Ticket: "T-2", Message: "FAIL auth: bad key " + key + "\nsecond line", Data: map[string]any{"attempt": maxAttempts}},
		{Type: bus.EventRunUsage, Project: "remy", Data: map[string]any{"pending": true, "held_usd": 1.0}},
		{Type: bus.EventRunUsage, Project: "remy", Data: map[string]any{"cost_usd": 0.42}},
	} {
		_, err := events.Publish(ev)
		must(t, err)
	}
	stop()
	stop() // twice is harmless

	mu.Lock()
	defer mu.Unlock()
	if len(posts) == 0 {
		t.Fatal("nothing was posted")
	}

	var titles, descriptions, footers []string
	for _, post := range posts {
		mentions, _ := post["allowed_mentions"].(map[string]any)
		if parse, ok := mentions["parse"].([]any); !ok || len(parse) != 0 {
			t.Errorf("pings are not switched off: %v", post["allowed_mentions"])
		}
		embed := embedOf(t, post)
		title, _ := embed["title"].(string)
		description, _ := embed["description"].(string)
		footer, _ := embed["footer"].(map[string]any)
		footerText, _ := footer["text"].(string)
		titles = append(titles, title)
		descriptions = append(descriptions, description)
		footers = append(footers, footerText)
		if _, ok := embed["color"]; !ok {
			t.Errorf("the card %q has no coloured edge", title)
		}
		if _, ok := embed["timestamp"]; !ok {
			t.Errorf("the card %q has no timestamp", title)
		}
	}

	all := strings.Join(titles, "\n") + "\n" + strings.Join(descriptions, "\n") + "\n" + strings.Join(footers, "\n")
	for _, want := range []string{
		"█████╗ ████████╗██████╗ ██╗   ██╗██╗", // the run opens with the wordmark
		"Watching this project.",
		"✗ Atrui stopped", // and closes with a card that says how it went
		"One task still needs you.",
		"✓ Tests passed • Committed “Add retries”",
		"[hidden]",      // the key is blanked
		"✗ 1 needs you", // the footer counts what needs a person
		"$0.42 today",   // and what it cost
	} {
		if !strings.Contains(all, want) {
			t.Errorf("the log lacks %q:\n%s", want, all)
		}
	}
	for _, unwanted := range []string{key, "second line", "not known yet"} {
		if strings.Contains(all, unwanted) {
			t.Errorf("the log should not contain %q:\n%s", unwanted, all)
		}
	}
	if strings.Contains(out.String(), server.URL) {
		t.Errorf("the webhook address was printed: %s", out.String())
	}
}

// The card's edge says how the run is going: crimson the moment anything needs
// a person, amber while work is going on, emerald when the batch is all done.
func TestTheCardEdgeSaysHowTheRunIsGoing(t *testing.T) {
	cases := []struct {
		name    string
		entries []logEntry
		want    string
	}{
		{"all done", []logEntry{{kind: kindDone}, {kind: kindDone}}, notify.ColourEmerald},
		{"work going on", []logEntry{{kind: kindDone}, {kind: kindWork}}, notify.ColourAmber},
		{"planning", []logEntry{{kind: kindPlan}}, notify.ColourAmber},
		{"a problem outranks the rest", []logEntry{{kind: kindDone}, {kind: kindWork}, {kind: kindProblem}}, notify.ColourCrimson},
	}
	for _, c := range cases {
		if got := cardColour(c.entries); got != c.want {
			t.Errorf("%s: edge is %s, want %s", c.name, got, c.want)
		}
	}
}

// The footer counts only what is true, so a fresh run does not open with a row
// of zeroes.
func TestTheFooterCountsOnlyWhatIsTrue(t *testing.T) {
	var fresh logTally
	if got := fresh.footer(); got != "" {
		t.Errorf("a fresh tally says %q", got)
	}

	tally := logTally{merged: 3, failed: 1, working: map[string]bool{"T-1": true}, spent: 1.5}
	got := tally.footer()
	for _, want := range []string{"✓ 3 done", "▸ 1 working", "✗ 1 needs you", "$1.50 today"} {
		if !strings.Contains(got, want) {
			t.Errorf("the footer %q lacks %q", got, want)
		}
	}
}

// A retry is not a new failure: only the last attempt counts, or a ticket that
// failed twice and then merged would still be reported as needing a person.
func TestARetryIsNotANewFailure(t *testing.T) {
	tally := logTally{}
	tally.take(bus.Event{Type: bus.EventTicketFailed, Ticket: "T-1", Data: map[string]any{"attempt": 1}})
	if tally.failed != 0 {
		t.Errorf("a first failure counted as final: %d", tally.failed)
	}
	tally.take(bus.Event{Type: bus.EventTicketFailed, Ticket: "T-1", Data: map[string]any{"attempt": maxAttempts}})
	if tally.failed != 1 {
		t.Errorf("the last attempt did not count: %d", tally.failed)
	}
}

// A ticket that starts and then merges is not still working, or the footer
// would claim work that has finished.
func TestAFinishedTicketStopsCountingAsWorking(t *testing.T) {
	tally := logTally{}
	tally.take(bus.Event{Type: bus.EventTicketStarted, Ticket: "T-1"})
	if len(tally.working) != 1 {
		t.Fatalf("working = %v", tally.working)
	}
	tally.take(bus.Event{Type: bus.EventTicketMerged, Ticket: "T-1"})
	if len(tally.working) != 0 || tally.merged != 1 {
		t.Fatalf("working = %v, merged = %d", tally.working, tally.merged)
	}
}

// The opening card names what is being watched and says what the symbols mean,
// so a person who joins the channel later can read it. It opens with the same
// block letters the terminal screen does, so the channel and the screen look
// like one program.
func TestTheOpeningCardExplainsTheSymbols(t *testing.T) {
	card := openingCard([]string{"remy", "atrui"}, time.Unix(1_700_000_000, 0))
	if !strings.HasPrefix(card.Description, "```\n") {
		t.Errorf("the wordmark is not in a code block: %s", card.Description)
	}
	for _, want := range []string{"**remy**", "**atrui**", "● planning", "▸ building", "✓ committed", "✗ needs you"} {
		if !strings.Contains(card.Description, want) {
			t.Errorf("the opening card lacks %q: %s", want, card.Description)
		}
	}
	if got := fieldOf(map[string]any{"fields": []any{
		map[string]any{"name": card.Fields[0].Name, "value": card.Fields[0].Value},
	}}, "Started"); got != "<t:1700000000:t>" {
		t.Errorf("the start time is %q, want Discord's own timestamp syntax", got)
	}
}

// The closing card is crimson when something was left needing a person,
// because that is the one thing worth scrolling back for.
func TestTheClosingCardIsCrimsonWhenSomethingNeedsAPerson(t *testing.T) {
	clean := (&activityLog{tally: logTally{merged: 2, started: time.Now()}}).closingCard()
	if clean.Colour != notify.ColourEmerald {
		t.Errorf("a clean run closed %s", clean.Colour)
	}
	if !strings.HasPrefix(clean.Title, "✓") {
		t.Errorf("a clean run closed with the title %q", clean.Title)
	}
	blocked := (&activityLog{tally: logTally{merged: 2, failed: 1, started: time.Now()}}).closingCard()
	if blocked.Colour != notify.ColourCrimson {
		t.Errorf("a blocked run closed %s", blocked.Colour)
	}
	if !strings.HasPrefix(blocked.Title, "✗") {
		t.Errorf("a blocked run closed with the title %q", blocked.Title)
	}
}

// The closing card leads with one plain sentence saying what the run came to,
// so a person who only reads the last message still knows where they stand.
func TestTheClosingCardSaysWhatTheRunCameTo(t *testing.T) {
	cases := []struct {
		name  string
		tally logTally
		want  string
	}{
		{"nothing happened", logTally{}, "Nothing was committed this run."},
		{"one task blocked", logTally{merged: 2, failed: 1}, "One task still needs you."},
		{"several blocked", logTally{merged: 2, failed: 3}, "3 tasks still need you."},
		{"the whole list", logTally{merged: 4, planned: 4}, "Everything on the list is done: 4 tasks committed."},
		{"part of the list", logTally{merged: 2, planned: 5}, "2 tasks committed."},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := c.tally.verdict(); !strings.Contains(got, c.want) {
				t.Errorf("verdict = %q, want it to say %q", got, c.want)
			}
		})
	}
}

// The footer draws how far the run has got as a bar, so a glance at the channel
// says whether it is nearly over. A bar with no total would be a lie, so there
// is none until the planner has said how many tasks there are.
func TestTheFooterDrawsHowFarTheRunHasGot(t *testing.T) {
	if got := (&logTally{merged: 3}).progressBar(); got != "" {
		t.Errorf("a tally with no plan drew %q", got)
	}
	cases := []struct {
		name  string
		tally logTally
		want  string
	}{
		{"nothing yet", logTally{planned: 10}, "▱▱▱▱▱▱▱▱▱▱ 0/10"},
		{"half", logTally{planned: 10, merged: 5}, "▰▰▰▰▰▱▱▱▱▱ 5/10"},
		{"nearly there", logTally{planned: 10, merged: 9}, "▰▰▰▰▰▰▰▰▰▱ 9/10"},
		{"all done", logTally{planned: 4, merged: 4}, "▰▰▰▰▰▰▰▰▰▰ 4/4"},
		// A task given up on is settled too, so the bar still fills.
		{"one given up on", logTally{planned: 2, merged: 1, failed: 1}, "▰▰▰▰▰▰▰▰▰▰ 2/2"},
		// More settled than planned cannot happen, but a bar must never
		// overflow if it does.
		{"over the total", logTally{planned: 2, merged: 5}, "▰▰▰▰▰▰▰▰▰▰ 2/2"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := c.tally.progressBar(); got != c.want {
				t.Errorf("bar = %q, want %q", got, c.want)
			}
		})
	}
}

// The bar replaces the plain count of finished work rather than repeating it,
// because the two say the same thing.
func TestTheBarReplacesTheFinishedCount(t *testing.T) {
	got := (&logTally{planned: 4, merged: 2}).footer()
	if strings.Contains(got, "✓ 2 done") {
		t.Errorf("the footer repeats the count the bar already shows: %q", got)
	}
	if !strings.Contains(got, "2/4") {
		t.Errorf("the footer lacks the bar: %q", got)
	}
}

// The title says how the batch is going in words as well as in colour, because
// a coloured edge is not something everyone can read.
func TestTheTitleSaysHowTheBatchIsGoing(t *testing.T) {
	l := &activityLog{}
	cases := []struct {
		name  string
		kinds []string
		want  string
	}{
		{"all finished", []string{kindDone, kindDone}, "remy · done"},
		{"work in flight", []string{kindDone, kindWork}, "remy · working"},
		{"planning", []string{kindPlan}, "remy · working"},
		// A problem outranks everything, because it is the one thing a
		// reader has to act on.
		{"something needs a person", []string{kindWork, kindProblem, kindDone}, "remy · needs you"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			entries := make([]logEntry, 0, len(c.kinds))
			for _, kind := range c.kinds {
				entries = append(entries, logEntry{project: "remy", kind: kind, text: "something"})
			}
			if got := l.card(entries).Title; got != c.want {
				t.Errorf("title = %q, want %q", got, c.want)
			}
		})
	}
}

// A batch that mixes projects names each line's project, because the card's
// title can no longer stand for all of them.
func TestAMixedBatchNamesEachProjectsLine(t *testing.T) {
	l := &activityLog{}
	card := l.card([]logEntry{
		{project: "remy", kind: kindDone, text: "Committed “Add retries”"},
		{project: "atrui", kind: kindDone, text: "Committed “Draw the mark”"},
	})
	if card.Title != "Atrui · done" {
		t.Errorf("title = %q, want the neutral one", card.Title)
	}
	for _, want := range []string{"**remy**", "**atrui**"} {
		if !strings.Contains(card.Description, want) {
			t.Errorf("the mixed batch lacks %q: %s", want, card.Description)
		}
	}
}

// A batch about one project puts that project in the title and leaves it out
// of the lines, so the same word is not printed twice on every row.
func TestASingleProjectBatchNamesItOnce(t *testing.T) {
	l := &activityLog{}
	card := l.card([]logEntry{{project: "remy", kind: kindDone, text: "Committed “Add retries”"}})
	if card.Title != "remy · done" {
		t.Errorf("title = %q", card.Title)
	}
	if strings.Contains(card.Description, "**remy**") {
		t.Errorf("the project is repeated in the lines: %s", card.Description)
	}
}

type fakeSink struct {
	down bool
	sent []notify.LogCard
}

func (s *fakeSink) Send(_ context.Context, card notify.LogCard) error {
	if s.down {
		return errors.New("no network")
	}
	s.sent = append(s.sent, card)
	return nil
}

// While Discord is unreachable lines wait, the outage is reported once, and the
// backlog is then sent in cards Discord will accept.
func TestDiscordLogKeepsLinesThroughAnOutage(t *testing.T) {
	sink := &fakeSink{down: true}
	reports := 0
	l := &activityLog{sink: sink, every: time.Hour, logf: func(string, ...any) { reports++ }}
	for range logQueueMax + 5 {
		l.add(logEntry{kind: kindWork, text: strings.Repeat("x", 90)})
	}

	l.send(t.Context())
	l.send(t.Context())
	if reports != 1 || len(l.queue) != logQueueMax {
		t.Fatalf("reports=%d queued=%d, want one report and %d lines kept", reports, len(l.queue), logQueueMax)
	}

	sink.down = false
	for len(l.queue) > 0 && l.send(t.Context()) {
	}
	if len(l.queue) != 0 || !strings.Contains(sink.sent[0].Description, "5 older lines left out") {
		t.Fatalf("queued=%d first card=%.80q", len(l.queue), sink.sent[0].Description)
	}
	for _, card := range sink.sent {
		if utf8.RuneCountInString(card.Description) > notify.MaxLogMessage {
			t.Errorf("a card of %d characters is too long for Discord", utf8.RuneCountInString(card.Description))
		}
	}
}

// A card that stands on its own is sent alone, so the opening message is never
// buried under a batch of lines.
func TestAStandaloneCardIsSentAlone(t *testing.T) {
	sink := &fakeSink{}
	l := &activityLog{sink: sink, logf: func(string, ...any) {}}
	l.addCard(notify.LogCard{Title: "Atrui is running"})
	l.add(logEntry{kind: kindDone, text: "Committed “Add retries”"})

	l.send(t.Context())
	if len(sink.sent) != 1 || sink.sent[0].Title != "Atrui is running" {
		t.Fatalf("the first card was %+v", sink.sent)
	}
	l.send(t.Context())
	if len(sink.sent) != 2 || sink.sent[1].Title != "Atrui · done" {
		t.Fatalf("the second card was %+v", sink.sent)
	}
}

// No webhook means no log, and a bad one is a warning rather than a failure.
func TestDiscordLogIsOptional(t *testing.T) {
	var out strings.Builder
	startDiscordLog("", &fleet{}, nil, &out, io.Discard)()
	if out.Len() != 0 {
		t.Errorf("nothing set, but it said %q", out.String())
	}
	startDiscordLog("not a link", &fleet{}, nil, &out, io.Discard)()
	if !strings.Contains(out.String(), "warning") {
		t.Errorf("a bad address should be warned about, got %q", out.String())
	}
}

// A card every few seconds with one line on it reads as a ticker. The log
// holds ordinary lines until the batch has had a moment to fill, but sends a
// problem the moment it appears, because that is the one thing a person has to
// act on.
func TestTheLogWaitsForABatchButNeverForAProblem(t *testing.T) {
	now := time.Now()
	cases := []struct {
		name  string
		queue []logEntry
		want  bool
	}{
		{"nothing waiting", nil, false},
		{"one fresh line", []logEntry{{kind: kindDone, at: now}}, false},
		{"one line that has waited", []logEntry{{kind: kindDone, at: now.Add(-logQuiet)}}, true},
		{"a problem, however fresh", []logEntry{{kind: kindDone, at: now}, {kind: kindProblem, at: now}}, true},
		{"a full batch", make([]logEntry, logBatchMax), true},
		{"a card that stands on its own", []logEntry{{card: &notify.LogCard{Title: "Atrui"}}}, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			l := &activityLog{queue: c.queue}
			if got := l.ready(); got != c.want {
				t.Errorf("ready = %v, want %v", got, c.want)
			}
		})
	}
}
