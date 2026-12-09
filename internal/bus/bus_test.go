package bus

import (
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"
)

func openMemory(t *testing.T) Bus {
	t.Helper()
	b, err := Open(":memory:")
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	t.Cleanup(func() { b.Close() })
	return b
}

func receive(t *testing.T, ch <-chan Event) Event {
	t.Helper()
	select {
	case ev := <-ch:
		return ev
	case <-time.After(2 * time.Second):
		t.Fatal("no event arrived")
		return Event{}
	}
}

func TestPublishFillsIDAndTime(t *testing.T) {
	b := openMemory(t)
	ev, err := b.Publish(Event{Type: EventNote, Message: "hello"})
	if err != nil {
		t.Fatal(err)
	}
	if ev.ID != 1 || ev.At.IsZero() {
		t.Fatalf("stored event = %+v, want ID 1 and a time", ev)
	}
	if _, err := b.Publish(Event{Type: "  "}); err == nil {
		t.Fatal("an event without a type was accepted")
	}
}

func TestSubscribeFiltersByType(t *testing.T) {
	b := openMemory(t)
	merged, cancelMerged := b.Subscribe(4, EventTicketMerged)
	defer cancelMerged()
	all, cancelAll := b.Subscribe(4)
	defer cancelAll()

	b.Publish(Event{Type: EventNote, Message: "first"})
	b.Publish(Event{Type: EventTicketMerged, Ticket: "T-1"})

	if got := receive(t, merged); got.Type != EventTicketMerged || got.Ticket != "T-1" {
		t.Fatalf("filtered subscriber got %+v", got)
	}
	if got := receive(t, all); got.Type != EventNote {
		t.Fatalf("unfiltered subscriber first got %+v", got)
	}
	if got := receive(t, all); got.Type != EventTicketMerged {
		t.Fatalf("unfiltered subscriber second got %+v", got)
	}
}

func TestSlowSubscriberNeverBlocksPublisher(t *testing.T) {
	b := openMemory(t)
	_, cancel := b.Subscribe(1) // never read
	defer cancel()

	done := make(chan struct{})
	go func() {
		for i := 0; i < 50; i++ {
			b.Publish(Event{Type: EventNote})
		}
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("publishing blocked on a full subscriber")
	}
}

func TestCancelClosesChannel(t *testing.T) {
	b := openMemory(t)
	ch, cancel := b.Subscribe(1)
	cancel()
	cancel() // a second call must be harmless
	if _, open := <-ch; open {
		t.Fatal("channel still open after cancel")
	}
}

func TestEventsSurviveReopen(t *testing.T) {
	path := filepath.Join(t.TempDir(), "log", "bus.db")
	b, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	b.Publish(Event{Type: EventRunUsage, Project: "p", Data: map[string]any{"usd": 0.25}})
	b.Close()

	b, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	got, err := b.Query(Filter{})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].Type != EventRunUsage || got[0].Data["usd"] != 0.25 {
		t.Fatalf("after reopen got %+v", got)
	}
}

func TestQueryFilters(t *testing.T) {
	b := openMemory(t)
	old := time.Now().Add(-time.Hour)
	b.Publish(Event{Type: EventNote, Project: "a", At: old})
	b.Publish(Event{Type: EventTicketMerged, Project: "a"})
	b.Publish(Event{Type: EventTicketMerged, Project: "b"})
	b.Publish(Event{Type: EventTicketFailed, Project: "a"})

	cases := []struct {
		name string
		f    Filter
		want int
	}{
		{"everything", Filter{}, 4},
		{"by type", Filter{Types: []string{EventTicketMerged}}, 2},
		{"two types", Filter{Types: []string{EventTicketMerged, EventTicketFailed}}, 3},
		{"by project", Filter{Project: "a"}, 3},
		{"since", Filter{Since: time.Now().Add(-time.Minute)}, 3},
		{"limit", Filter{Limit: 2}, 2},
	}
	for _, c := range cases {
		got, err := b.Query(c.f)
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		if len(got) != c.want {
			t.Errorf("%s: got %d events, want %d", c.name, len(got), c.want)
		}
	}
	newest, _ := b.Query(Filter{Limit: 1})
	if newest[0].Type != EventTicketFailed {
		t.Errorf("query is not newest first: %+v", newest[0])
	}
}

func TestPublishAfterClose(t *testing.T) {
	b, _ := Open(":memory:")
	ch, _ := b.Subscribe(1)
	b.Close()
	if _, open := <-ch; open {
		t.Fatal("subscription survived Close")
	}
	if _, err := b.Publish(Event{Type: EventNote}); err == nil {
		t.Fatal("publish after close succeeded")
	}
}

func TestLongMessageIsCut(t *testing.T) {
	b := openMemory(t)
	long := make([]byte, maxMessageBytes+100)
	for i := range long {
		long[i] = 'x'
	}
	ev, _ := b.Publish(Event{Type: EventNote, Message: string(long)})
	if len(ev.Message) > maxMessageBytes+3 {
		t.Fatalf("message kept %d bytes", len(ev.Message))
	}
}

func TestTruncateStaysWithinTheLimit(t *testing.T) {
	long := strings.Repeat("é", 500) // two bytes each, so a blind cut splits one
	for _, max := range []int{0, 1, 3, 4, 10, 101} {
		got := truncate(long, max)
		if len(got) > max {
			t.Errorf("truncate(%d) is %d bytes (%q), over the limit", max, len(got), got)
		}
		if !utf8.ValidString(got) {
			t.Errorf("truncate(%d) split a character: %q", max, got)
		}
	}
}

func TestConcurrentMultiHandleOnDiskBus(t *testing.T) {
	path := filepath.Join(t.TempDir(), "log", "bus.db")
	b1, err := Open(path)
	if err != nil {
		t.Fatalf("open b1: %v", err)
	}
	defer b1.Close()
	b2, err := Open(path)
	if err != nil {
		t.Fatalf("open b2: %v", err)
	}
	defer b2.Close()

	const perHandle = 15
	errs := make(chan error, perHandle*4)
	var wg sync.WaitGroup
	for i := 0; i < perHandle; i++ {
		wg.Add(2)
		go func(idx int) {
			defer wg.Done()
			if _, err := b1.Publish(Event{Type: EventNote, Message: fmt.Sprintf("b1-%d", idx)}); err != nil {
				errs <- fmt.Errorf("b1 publish: %w", err)
			}
			if _, err := b1.Query(Filter{Limit: 10}); err != nil {
				errs <- fmt.Errorf("b1 query: %w", err)
			}
		}(i)
		go func(idx int) {
			defer wg.Done()
			if _, err := b2.Publish(Event{Type: EventNote, Message: fmt.Sprintf("b2-%d", idx)}); err != nil {
				errs <- fmt.Errorf("b2 publish: %w", err)
			}
			if _, err := b2.Query(Filter{Limit: 10}); err != nil {
				errs <- fmt.Errorf("b2 query: %w", err)
			}
		}(i)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Error(err)
	}
	got, err := b1.Query(Filter{Limit: 100})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != perHandle*2 {
		t.Errorf("stored events = %d, want %d", len(got), perHandle*2)
	}
}
