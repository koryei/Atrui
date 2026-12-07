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
	page := string(indexHTML)
	if !strings.Contains(page, `id="ipc"`) || !strings.Contains(page, "hidden") {
		t.Error("the footer has no IPC line that starts hidden")
	}
	app := moduleText(t, "app.js")
	for _, want := range []string{"Agent socket · p50 ", "slower than the 0.5 ms promise", "within_budget"} {
		if !strings.Contains(app, want) {
			t.Errorf("the app is missing %q", want)
		}
	}
}

func TestThePageSpeaksPlainlyWhenItCannotLoadOrIsLookOnly(t *testing.T) {
	api := moduleText(t, "api.js")
	for _, want := range []string{
		"The daemon is not answering. Is Atrui still running?",
		"Your invite lets you look, not change the work.",
		"plainError(response.status)",
	} {
		if !strings.Contains(api, want) {
			t.Errorf("api.js is missing %q", want)
		}
	}
}

// Principle: numbers never move the layout. One rule sets tabular figures for
// every element, and the IPC line in the footer is in that family.
func TestTabularFiguresAreSetOnceForEveryElement(t *testing.T) {
	css := moduleText(t, "app.css")
	if !strings.Contains(css, "font-variant-numeric: tabular-nums") {
		t.Error("the .num primitive does not keep figures tabular")
	}
	// It is scoped to .num on purpose: a global rule resets every font
	// shorthand on the page and is how the figures drifted apart before.
	if strings.Contains(css, "tabular-nums !important") {
		t.Error("the figures are forced globally; scope them to .num")
	}
}
