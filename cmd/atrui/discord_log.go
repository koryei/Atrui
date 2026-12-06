package main

import (
	"context"
	"fmt"
	"io"
	"regexp"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/koryei/atrui/internal/bus"
	"github.com/koryei/atrui/internal/notify"
)

// The running log in Discord: the same plain sentences the workspace shows,
// posted to a channel so you can follow a run from your phone.

const (
	// logWebhookEnv holds the Discord webhook for the log. It is a secret, so
	// it belongs in .env. Without it nothing is sent.
	logWebhookEnv = "ATRUI_LOG_WEBHOOK_URL"
	// logEvery is how long lines are collected before they are sent as one
	// message. Discord allows about 30 webhook messages a minute.
	logEvery = 3 * time.Second
	// logQueueMax bounds the lines kept while Discord cannot be reached.
	logQueueMax = 300
	// logDetailMax is how much of an error's first line is quoted.
	logDetailMax = 200
	// logFinalWait is how long stopping may spend sending what is left.
	logFinalWait = 10 * time.Second
)

// logSymbols mark each kind of line, as the dashboard does.
var logSymbols = map[string]string{kindPlan: "●", kindWork: "▸", kindDone: "✓", kindProblem: "✗"}

// addressPassword matches the "user:password@" part of an address.
var addressPassword = regexp.MustCompile(`://[^/\s:@]+:[^/\s@]+@`)

// hideSecrets blanks anything that looks like a key or password. Everything
// that leaves for Discord goes through it, because test output can quote one.
func hideSecrets(text string) string {
	text = addressPassword.ReplaceAllString(text, "://[hidden]@")
	return longToken.ReplaceAllString(text, "[hidden]")
}

// logLine turns an event into one entry of the log. Events people do not need
// to read return false.
func logLine(ev bus.Event, titleOf func(ticket string) string) (string, bool) {
	// "Cost not known yet" would follow every run; the settled cost comes later.
	if ev.Type == bus.EventRunUsage && dataBool(ev, "pending") {
		return "", false
	}
	view, ok := describeEvent(ev, titleOf)
	if !ok {
		return "", false
	}
	line := logSymbols[view.Kind] + " "
	if ev.Project != "" {
		line += "**" + ev.Project + "** · "
	}
	line += hideSecrets(view.Text)
	// Secrets are hidden before cutting: half a key would no longer look like one.
	if detail := hideSecrets(strings.TrimSpace(firstLine(view.Detail))); detail != "" {
		line += "\n> " + shorten(detail, logDetailMax)
	}
	return line, true
}

// activityLog collects lines and sends them in batches. Only its own goroutine
// touches the queue.
type activityLog struct {
	sink    notify.LogSink
	every   time.Duration
	titleOf func(project, ticket string) string
	logf    func(format string, args ...any)

	queue   []string
	dropped int  // old lines thrown away since the last message that got through
	failing bool // so an outage is reported once, not every few seconds
}

// start follows the event bus until stop is called. stop sends what is left,
// and calling it twice is harmless.
func (l *activityLog) start(events bus.Bus, opening string) (stop func()) {
	incoming, unsubscribe := events.Subscribe(1024)
	quit, done := make(chan struct{}), make(chan struct{})
	l.add(opening)
	go func() {
		defer close(done)
		tick := time.NewTicker(l.every)
		defer tick.Stop()
		for {
			select {
			case ev := <-incoming:
				l.take(ev)
			case <-tick.C:
				l.send(context.Background())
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

// finish reads the events already waiting and sends everything, within a limit.
func (l *activityLog) finish(incoming <-chan bus.Event) {
	for len(incoming) > 0 {
		l.take(<-incoming)
	}
	l.add("● Atrui stopped")
	ctx, cancel := context.WithTimeout(context.Background(), logFinalWait)
	defer cancel()
	for len(l.queue) > 0 && l.send(ctx) {
	}
}

func (l *activityLog) take(ev bus.Event) {
	line, ok := logLine(ev, func(ticket string) string { return l.titleOf(ev.Project, ticket) })
	if ok {
		l.add(line)
	}
}

func (l *activityLog) add(line string) {
	l.queue = append(l.queue, line)
	if extra := len(l.queue) - logQueueMax; extra > 0 {
		l.queue, l.dropped = l.queue[extra:], l.dropped+extra
	}
}

// send posts as many waiting lines as fit in one message. It reports whether
// they got through; if not, they stay queued for the next try.
func (l *activityLog) send(ctx context.Context) bool {
	if len(l.queue) == 0 {
		return true
	}
	message := ""
	if l.dropped > 0 {
		message = fmt.Sprintf("… %s left out while Discord was unreachable\n", plural(l.dropped, "older line"))
	}
	count := 0
	for _, line := range l.queue {
		if count > 0 && utf8.RuneCountInString(message)+utf8.RuneCountInString(line) >= notify.MaxLogMessage {
			break
		}
		message += line + "\n"
		count++
	}
	if err := l.sink.Send(ctx, strings.TrimSpace(message)); err != nil {
		if !l.failing {
			l.logf("the Discord log is not getting through, will keep trying: %v", err)
		}
		l.failing = true
		return false
	}
	l.queue, l.dropped, l.failing = l.queue[count:], 0, false
	return true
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
	return l.start(events, "● Atrui started · "+strings.Join(names, ", "))
}
