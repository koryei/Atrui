package main

import (
	"context"
	"fmt"
	"io"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/koryei/atrui/internal/bus"
	"github.com/koryei/atrui/internal/notify"
	"github.com/koryei/atrui/internal/tui"
)

// The running log in Discord: the same plain sentences the workspace shows,
// posted to a channel so you can follow a run from your phone.
//
// It is sent as cards rather than as a wall of text. Each card has a coloured
// edge that says how the run is going, the lines themselves, and a footer that
// counts what has finished, what is still going, what needs a person and what
// it has cost. The run opens with a card that says what is being watched and
// closes with one that says what it came to, so the channel reads as a story
// with a beginning and an end rather than as a stream of fragments.

const (
	// logWebhookEnv holds the Discord webhook for the log. It is a secret, so
	// it belongs in .env. Without it nothing is sent.
	logWebhookEnv = "ATRUI_LOG_WEBHOOK_URL"
	// logEvery is how often the log looks at what is waiting. Discord allows
	// about 30 webhook messages a minute, so this is well inside the limit.
	logEvery = 3 * time.Second
	// logQuiet is how long the oldest waiting line is held before it is sent.
	// A card every three seconds would read as a ticker; a card every few
	// seconds reads as a story.
	logQuiet = 6 * time.Second
	// logBatchMax is how many lines are worth holding back for. Past this the
	// card goes out whether or not the batch has had its moment.
	logBatchMax = 8
	// logQueueMax bounds the lines kept while Discord cannot be reached.
	logQueueMax = 300
	// logDetailMax is how much of an error's first line is quoted.
	logDetailMax = 200
	// logFinalWait is how long stopping may spend sending what is left.
	logFinalWait = 10 * time.Second
)

// logSymbols mark each kind of line, as the dashboard does. They are the same
// four the terminal screen uses, so a person who has seen one recognises the
// other.
var logSymbols = map[string]string{kindPlan: "●", kindWork: "▸", kindDone: "✓", kindProblem: "✗"}

// addressPassword matches the "user:password@" part of an address.
var addressPassword = regexp.MustCompile(`://[^/\s:@]+:[^/\s@]+@`)

// hideSecrets blanks anything that looks like a key or password. Everything
// that leaves for Discord goes through it, because test output can quote one.
func hideSecrets(text string) string {
	text = addressPassword.ReplaceAllString(text, "://[hidden]@")
	return longToken.ReplaceAllString(text, "[hidden]")
}

// logEntry is one thing waiting to be sent: a line to batch with its
// neighbours, or a whole card that stands on its own.
type logEntry struct {
	project string
	kind    string
	text    string
	detail  string
	at      time.Time
	// card, when set, is sent by itself instead of being batched. The opening
	// and closing messages use it, because they are about the run rather than
	// about one task.
	card *notify.LogCard
}

// logLine turns an event into one entry of the log. Events people do not need
// to read return false.
func logLine(ev bus.Event, titleOf func(ticket string) string) (logEntry, bool) {
	// "Cost not known yet" would follow every run; the settled cost comes later.
	if ev.Type == bus.EventRunUsage && dataBool(ev, "pending") {
		return logEntry{}, false
	}
	view, ok := describeEvent(ev, titleOf)
	if !ok {
		return logEntry{}, false
	}
	entry := logEntry{
		project: ev.Project,
		kind:    view.Kind,
		text:    hideSecrets(view.Text),
		at:      ev.At,
	}
	// Secrets are hidden before cutting: half a key would no longer look like one.
	if detail := hideSecrets(strings.TrimSpace(firstLine(view.Detail))); detail != "" {
		entry.detail = shorten(detail, logDetailMax)
	}
	return entry, true
}

// logTally is what a card's footer counts: how much of the run has finished,
// how much is still going, how much needs a person, and what it has cost.
type logTally struct {
	merged  int
	failed  int
	planned int // how many tasks the planner put on the list
	working map[string]bool
	spent   float64
	started time.Time
}

// take folds one event into the tally. It reads the same events the lines are
// made from, so the footer can never disagree with the lines above it.
func (t *logTally) take(ev bus.Event) {
	if t.working == nil {
		t.working = map[string]bool{}
	}
	switch ev.Type {
	case bus.EventGoalPlanned:
		// Every goal adds its tasks to the list, so the bar counts the whole
		// run rather than only the goal that was planned last.
		if n := dataInt(ev, "tasks"); n > 0 {
			t.planned += n
		}
	case bus.EventTicketStarted:
		if ev.Ticket != "" {
			t.working[ev.Ticket] = true
		}
	case bus.EventTicketMerged:
		delete(t.working, ev.Ticket)
		t.merged++
	case bus.EventTicketFailed:
		delete(t.working, ev.Ticket)
		// A retry is not a new failure: only the last attempt counts.
		if dataInt(ev, "attempt") >= maxAttempts {
			t.failed++
		}
	case bus.EventRunUsage:
		if cost, ok := ev.Data["cost_usd"].(float64); ok && cost > 0 {
			t.spent += cost
		}
	}
}

// footer is the quiet line under the lines: how far the run has got, what is
// still going, what needs a person, what it cost and how long it has been
// running. Only the parts that are true are shown, so a fresh run does not open
// with a row of zeroes.
func (t *logTally) footer() string {
	var parts []string
	if bar := t.progressBar(); bar != "" {
		parts = append(parts, bar)
	} else if t.merged > 0 {
		// Without a plan to measure against, the count is all there is.
		parts = append(parts, fmt.Sprintf("✓ %d done", t.merged))
	}
	if n := len(t.working); n > 0 {
		parts = append(parts, fmt.Sprintf("▸ %d working", n))
	}
	if t.failed > 0 {
		parts = append(parts, fmt.Sprintf("✗ %d needs you", t.failed))
	}
	if t.spent > 0 {
		parts = append(parts, fmt.Sprintf("$%.2f today", t.spent))
	}
	if !t.started.IsZero() {
		if d := time.Since(t.started); d >= time.Minute {
			parts = append(parts, fmt.Sprintf("%dm in", int(d.Minutes())))
		}
	}
	return strings.Join(parts, " · ")
}

// progressBar draws how much of the planned list is settled — committed or
// given up on — as ten cells and a count. It is empty until the planner has
// said how many tasks there are, because a bar with no total is a lie.
func (t *logTally) progressBar() string {
	if t.planned <= 0 {
		return ""
	}
	done := min(t.merged+t.failed, t.planned)
	const cells = 10
	filled := (done*cells + t.planned/2) / t.planned // rounded, so it never lags
	filled = min(max(filled, 0), cells)
	return strings.Repeat("▰", filled) + strings.Repeat("▱", cells-filled) +
		fmt.Sprintf(" %d/%d", done, t.planned)
}

// activityLog collects lines and sends them in cards. Only its own goroutine
// touches the queue.
type activityLog struct {
	sink    notify.LogSink
	every   time.Duration
	titleOf func(project, ticket string) string
	logf    func(format string, args ...any)

	queue   []logEntry
	tally   logTally
	dropped int  // old lines thrown away since the last card that got through
	failing bool // so an outage is reported once, not every few seconds
}

// start follows the event bus until stop is called. stop sends what is left,
// and calling it twice is harmless.
func (l *activityLog) start(events bus.Bus, opening notify.LogCard) (stop func()) {
	incoming, unsubscribe := events.Subscribe(1024)
	quit, done := make(chan struct{}), make(chan struct{})
	l.tally.started = time.Now()
	l.addCard(opening)
	go func() {
		defer close(done)
		tick := time.NewTicker(l.every)
		defer tick.Stop()
		for {
			select {
			case ev := <-incoming:
				l.take(ev)
			case <-tick.C:
				if l.ready() {
					l.send(context.Background())
				}
			case <-quit:
				l.finish(incoming)
				return
			}
		}
	}()
	var once sync.Once
	return func() {
		once.Do(func() {
			close(quit)
			<-done
			unsubscribe()
		})
	}
}

// ready says whether what is waiting is worth a card yet. A problem goes out at
// once, because it is the one thing a person has to act on. Everything else
// waits a few seconds so that a busy run arrives as a few full cards rather
// than as a stream of one-line ones.
func (l *activityLog) ready() bool {
	if len(l.queue) == 0 {
		return false
	}
	// A card that stands on its own is never held back.
	if l.queue[0].card != nil {
		return true
	}
	if len(l.queue) >= logBatchMax {
		return true
	}
	for _, entry := range l.queue {
		if entry.kind == kindProblem {
			return true
		}
	}
	return time.Since(l.queue[0].at) >= logQuiet
}

// finish reads the events already waiting and sends everything, within a limit.
func (l *activityLog) finish(incoming <-chan bus.Event) {
	for len(incoming) > 0 {
		l.take(<-incoming)
	}
	l.addCard(l.closingCard())
	ctx, cancel := context.WithTimeout(context.Background(), logFinalWait)
	defer cancel()
	for len(l.queue) > 0 && l.send(ctx) {
	}
}

func (l *activityLog) take(ev bus.Event) {
	l.tally.take(ev)
	entry, ok := logLine(ev, func(ticket string) string { return l.titleOf(ev.Project, ticket) })
	if ok {
		l.add(entry)
	}
}

func (l *activityLog) add(entry logEntry) {
	l.queue = append(l.queue, entry)
	if extra := len(l.queue) - logQueueMax; extra > 0 {
		l.queue, l.dropped = l.queue[extra:], l.dropped+extra
	}
}

// addCard queues a card that stands on its own, such as the opening message.
func (l *activityLog) addCard(card notify.LogCard) {
	l.add(logEntry{card: &card})
}

// send posts as many waiting lines as fit in one card. It reports whether they
// got through; if not, they stay queued for the next try.
func (l *activityLog) send(ctx context.Context) bool {
	if len(l.queue) == 0 {
		return true
	}
	// A card that stands on its own goes first and goes alone.
	if card := l.queue[0].card; card != nil {
		if err := l.sink.Send(ctx, *card); err != nil {
			l.report(err)
			return false
		}
		l.queue, l.dropped, l.failing = l.queue[1:], 0, false
		return true
	}

	// Take as many lines as fit, measured as they will actually be drawn
	// rather than as their parts, so a card never comes out too long.
	project := batchProject(l.queue)
	budget := notify.MaxLogMessage
	if l.dropped > 0 {
		// Room for the note that says how much was left out.
		budget -= 60
	}
	count, size := 0, 0
	for _, entry := range l.queue {
		if entry.card != nil {
			break // a card that stands on its own ends the batch
		}
		n := utf8.RuneCountInString(lineText(entry, project)) + 1
		if count > 0 && size+n > budget {
			break
		}
		size += n
		count++
	}
	card := l.card(l.queue[:count])
	if l.dropped > 0 {
		card.Description = fmt.Sprintf("… %s left out while Discord was unreachable\n",
			plural(l.dropped, "older line")) + card.Description
	}
	if err := l.sink.Send(ctx, card); err != nil {
		l.report(err)
		return false
	}
	l.queue, l.dropped, l.failing = l.queue[count:], 0, false
	return true
}

// report says once that Discord is not answering, rather than every few
// seconds for as long as the outage lasts.
func (l *activityLog) report(err error) {
	if !l.failing {
		l.logf("the Discord log is not getting through, will keep trying: %v", err)
	}
	l.failing = true
}

// batchProject is the project a batch is about, or "" when it mixes several.
// A batch about one project puts that project in the card's title, so the
// lines do not have to repeat it on every row.
func batchProject(entries []logEntry) string {
	if len(entries) == 0 {
		return ""
	}
	project := entries[0].project
	for _, entry := range entries {
		if entry.project != project {
			return ""
		}
	}
	return project
}

// lineText is one entry as it appears on a card: the symbol, the sentence, the
// project when the batch mixes them, and the detail in a quote block. The
// quote block keeps raw text visibly separate from the sentence, which is the
// same thing ctrl+d does on the screen.
func lineText(entry logEntry, project string) string {
	line := logSymbols[entry.kind] + " " + entry.text
	if project == "" && entry.project != "" {
		line = logSymbols[entry.kind] + " **" + entry.project + "** · " + entry.text
	}
	if entry.detail != "" {
		line += "\n> " + entry.detail
	}
	return line
}

// card lays a batch of lines out as one card.
func (l *activityLog) card(entries []logEntry) notify.LogCard {
	project := batchProject(entries)
	lines := make([]string, 0, len(entries))
	for _, entry := range entries {
		lines = append(lines, lineText(entry, project))
	}

	title := project
	if title == "" {
		title = "Atrui"
	}
	return notify.LogCard{
		Title:       title + " · " + cardState(entries),
		Description: strings.Join(lines, "\n"),
		Colour:      cardColour(entries),
		Footer:      l.tally.footer(),
		At:          time.Now(),
	}
}

// cardState is the word after the project in a card's title. The coloured edge
// already says how the batch is going, but colour alone is not something
// everyone can read, so the title says it in words too.
func cardState(entries []logEntry) string {
	state := "done"
	for _, entry := range entries {
		switch entry.kind {
		case kindProblem:
			return "needs you"
		case kindWork, kindPlan:
			state = "working"
		}
	}
	return state
}

// cardColour is the card's edge: crimson the moment anything needs a person,
// amber while work is going on, and emerald when the batch is all finished
// work. A problem outranks everything, because it is the one thing a reader
// has to act on.
func cardColour(entries []logEntry) string {
	colour := notify.ColourEmerald
	for _, entry := range entries {
		switch entry.kind {
		case kindProblem:
			return notify.ColourCrimson
		case kindWork, kindPlan:
			colour = notify.ColourAmber
		}
	}
	return colour
}

// openingCard is the first thing in the channel: the wordmark, what is being
// watched, when it started, and what the symbols mean. The wordmark is set in
// the same block letters the terminal screen opens with, so the channel and
// the screen look like one program.
func openingCard(names []string, at time.Time) notify.LogCard {
	watched := "this project"
	if len(names) > 0 {
		watched = "**" + strings.Join(names, "**, **") + "**"
	}
	return notify.LogCard{
		Description: "```\n" + tui.Banner("ATRUI") + "\n```\n\n" +
			"Watching " + watched + ".\n\n" +
			"● planning   ▸ building   ✓ committed   ✗ needs you",
		Colour: notify.ColourAmber,
		Fields: []notify.LogField{
			{Name: "Started", Value: discordTime(at), Inline: true},
		},
		Footer: "Every few seconds, what Atrui is doing.",
		At:     at,
	}
}

// closingCard is the last thing in the channel: what the run came to. It is
// crimson when something was left needing a person, because that is the one
// thing worth scrolling back for.
func (l *activityLog) closingCard() notify.LogCard {
	card := notify.LogCard{
		Title:       "✓ Atrui stopped",
		Description: l.tally.verdict(),
		Colour:      notify.ColourEmerald,
		Footer:      "Start it again with `atrui`.",
		At:          time.Now(),
	}
	if l.tally.failed > 0 {
		card.Title = "✗ Atrui stopped"
		card.Colour = notify.ColourCrimson
	}
	card.Fields = []notify.LogField{
		{Name: "Committed", Value: fmt.Sprintf("%d", l.tally.merged), Inline: true},
		{Name: "Needed you", Value: fmt.Sprintf("%d", l.tally.failed), Inline: true},
		{Name: "Spent", Value: fmt.Sprintf("$%.2f", l.tally.spent), Inline: true},
	}
	if d := time.Since(l.tally.started); l.tally.started.IsZero() || d < time.Minute {
		card.Fields = append(card.Fields, notify.LogField{Name: "Ran for", Value: "under a minute", Inline: true})
	} else {
		card.Fields = append(card.Fields, notify.LogField{Name: "Ran for", Value: fmt.Sprintf("%dm", int(d.Minutes())), Inline: true})
	}
	return card
}

// verdict is the one sentence the closing card leads with: what the run came
// to, in the plainest words that are still true.
func (t *logTally) verdict() string {
	switch {
	case t.failed == 1:
		return "One task still needs you. Scroll up for the first error."
	case t.failed > 1:
		return fmt.Sprintf("%d tasks still need you. Scroll up for the first error.", t.failed)
	case t.merged == 0:
		return "Nothing was committed this run."
	case t.planned > 0 && t.merged >= t.planned:
		return fmt.Sprintf("Everything on the list is done: %s committed.", plural(t.merged, "task"))
	default:
		return fmt.Sprintf("%s committed.", plural(t.merged, "task"))
	}
}

// discordTime is a moment in Discord's own timestamp syntax, which every
// reader sees in their own time zone.
func discordTime(at time.Time) string {
	return "<t:" + strconv.FormatInt(at.Unix(), 10) + ":t>"
}

// startDiscordLog sends this run's activity to the webhook, if one is set. A
// bad address is a warning, never a reason not to run. The returned stop is
// always safe to call.
func startDiscordLog(webhook string, f *fleet, events bus.Bus, out, diag io.Writer) (stop func()) {
	if strings.TrimSpace(webhook) == "" {
		return func() {}
	}
	sink, err := notify.NewDiscordLog(notify.Config{WebhookURL: strings.TrimSpace(webhook)})
	if err != nil {
		fmt.Fprintf(out, "warning: %s is not usable, so no log is sent to Discord: %v\n", logWebhookEnv, err)
		return func() {}
	}
	var names []string
	for _, r := range f.runs {
		names = append(names, r.name)
	}
	l := &activityLog{
		sink:  sink,
		every: logEvery,
		titleOf: func(project, ticket string) string {
			for _, r := range f.runs {
				if r.name != project {
					continue
				}
				for _, t := range r.orch.ticketList() {
					if t.ID == ticket {
						return t.Title
					}
				}
			}
			return ""
		},
		logf: func(format string, args ...any) { fmt.Fprintf(diag, format+"\n", args...) },
	}
	fmt.Fprintln(out, "Sending the activity log to Discord")
	return l.start(events, openingCard(names, time.Now()))
}
