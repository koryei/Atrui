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

// A run's events reach the webhook as plain sentences, without pings and
// without anything that looks like a key.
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
		{Type: bus.EventTicketMerged, Project: "remy", Message: "Add retries", Data: map[string]any{"tested": true}},
		{Type: bus.EventTicketFailed, Project: "remy", Message: "FAIL auth: bad key " + key + "\nsecond line"},
		{Type: bus.EventRunUsage, Project: "remy", Data: map[string]any{"pending": true, "held_usd": 1.0}},
	} {
		_, err := events.Publish(ev)
		must(t, err)
	}
	stop()
	stop() // twice is harmless

	mu.Lock()
	defer mu.Unlock()
	var all strings.Builder
	for _, post := range posts {
		all.WriteString(post["content"].(string) + "\n")
		mentions, _ := post["allowed_mentions"].(map[string]any)
		if parse, ok := mentions["parse"].([]any); !ok || len(parse) != 0 {
			t.Errorf("pings are not switched off: %v", post["allowed_mentions"])
		}
	}
	log := all.String()
	for _, want := range []string{"Atrui started", "✓ **remy** · Tests passed • Committed “Add retries”", "[hidden]", "Atrui stopped"} {
		if !strings.Contains(log, want) {
			t.Errorf("the log lacks %q:\n%s", want, log)
		}
	}
	for _, unwanted := range []string{key, "second line", "not known yet"} {
		if strings.Contains(log, unwanted) {
			t.Errorf("the log should not contain %q:\n%s", unwanted, log)
		}
	}
	if strings.Contains(out.String(), server.URL) {
		t.Errorf("the webhook address was printed: %s", out.String())
	}
}

type fakeSink struct {
	down bool
	sent []string
}

func (s *fakeSink) Send(_ context.Context, content string) error {
	if s.down {
		return errors.New("no network")
	}
	s.sent = append(s.sent, content)
	return nil
}

// While Discord is unreachable lines wait, the outage is reported once, and the
// backlog is then sent in messages Discord will accept.
func TestDiscordLogKeepsLinesThroughAnOutage(t *testing.T) {
	sink := &fakeSink{down: true}
	reports := 0
	l := &activityLog{sink: sink, every: time.Hour, logf: func(string, ...any) { reports++ }}
	for range logQueueMax + 5 {
		l.add(strings.Repeat("x", 90))
	}

	l.send(t.Context())
	l.send(t.Context())
	if reports != 1 || len(l.queue) != logQueueMax {
		t.Fatalf("reports=%d queued=%d, want one report and %d lines kept", reports, len(l.queue), logQueueMax)
	}

	sink.down = false
	for len(l.queue) > 0 && l.send(t.Context()) {
	}
	if len(l.queue) != 0 || !strings.Contains(sink.sent[0], "5 older lines left out") {
		t.Fatalf("queued=%d first message=%.80q", len(l.queue), sink.sent[0])
	}
	for _, message := range sink.sent {
		if utf8.RuneCountInString(message) > notify.MaxLogMessage {
			t.Errorf("a message of %d characters is too long for Discord", utf8.RuneCountInString(message))
		}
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
