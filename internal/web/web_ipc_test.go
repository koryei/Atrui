package web

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestStatusCarriesTheLiveSocketSpeed(t *testing.T) {
	want := Status{IPC: &IPCView{Samples: 40, P50Micros: 24, P95Micros: 74, WithinBudget: true}}
	srv := startTestServer(t, fakeProvider{status: want})
	_, body := get(t, "http://"+srv.Addr()+"/api/status")

	var got Status
	if err := json.Unmarshal([]byte(body), &got); err != nil {
		t.Fatal(err)
	}
	if got.IPC == nil || got.IPC.P50Micros != 24 || got.IPC.P95Micros != 74 || !got.IPC.WithinBudget {
		t.Fatalf("got %+v", got.IPC)
	}
}

func TestWithoutAMeasurementTheStatusSaysNothingAboutSpeed(t *testing.T) {
	srv := startTestServer(t, fakeProvider{})
	_, body := get(t, "http://"+srv.Addr()+"/api/status")
	if strings.Contains(body, `"ipc"`) {
		t.Fatalf("an unmeasured speed must be left out, not shown as zero: %s", body)
	}
}

func TestThePageShowsTheSocketSpeedInItsFooterAndHidesItUntilMeasured(t *testing.T) {
	t.Skip("the page is being rebuilt as the app; this check is ported when its view lands")
	srv := startTestServer(t, fakeProvider{})
	_, page := get(t, "http://"+srv.Addr()+"/")
	for _, want := range []string{`id="ipc" hidden`, "Agent socket · p50 ", "slower than the 0.5 ms promise", "drawIPC(s)"} {
		if !strings.Contains(page, want) {
			t.Errorf("page is missing %q", want)
		}
	}
}

func TestThePageSpeaksPlainlyWhenItCannotLoadOrIsLookOnly(t *testing.T) {
	t.Skip("the page is being rebuilt as the app; this check is ported when its view lands")
	srv := startTestServer(t, fakeProvider{})
	_, page := get(t, "http://"+srv.Addr()+"/")
	for _, want := range []string{
		"Cannot reach Atrui yet. Check that it is running",
		"Goals the owner adds will appear here as they happen. You can watch, but not add.",
		"text: plainError(err)",
	} {
		if !strings.Contains(page, want) {
			t.Errorf("page is missing %q", want)
		}
	}
	if strings.Contains(page, "text: err.message") {
		t.Error("a raw error message reaches the page")
	}
}

// Principle: numbers never move the layout. One rule sets tabular figures for
// every element, and the IPC line in the footer is in that family.
func TestTabularFiguresAreSetOnceForEveryElement(t *testing.T) {
	t.Skip("the page is being rebuilt as the app; this check is ported when its view lands")
	srv := startTestServer(t, fakeProvider{})
	_, page := get(t, "http://"+srv.Addr()+"/")
	if !strings.Contains(page, "*, *::before, *::after { font-variant-numeric: tabular-nums !important; }") {
		t.Error("the global tabular-nums rule is gone")
	}
}
