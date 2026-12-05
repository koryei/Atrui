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
	srv := startTestServer(t, fakeProvider{})
	_, page := get(t, "http://"+srv.Addr()+"/")
	for _, want := range []string{`id="ipc" hidden`, "Agent socket · p50 ", "slower than the 0.5 ms promise", "drawIPC(s)"} {
		if !strings.Contains(page, want) {
			t.Errorf("page is missing %q", want)
		}
	}
}
