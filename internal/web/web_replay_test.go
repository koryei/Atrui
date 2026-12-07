package web

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

type fakeReplay map[string]ReplayView

func (f fakeReplay) Replay(_ context.Context, goal string) (ReplayView, error) {
	if v, ok := f[goal]; ok {
		return v, nil
	}
	return ReplayView{}, ErrNotFound
}

func startReplayServer(t *testing.T, feed ReplayFeed) string {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	srv, err := StartServerWith(ctx, "127.0.0.1:0", fakeProvider{}, Options{
		Access: tokens{"view-token": "viewer"}, Replay: feed,
	})
	if err != nil {
		t.Fatal(err)
	}
	return "http://" + srv.Addr()
}

func TestAReplayIsServedAsJSONToAnyoneWhoMayLook(t *testing.T) {
	base := startReplayServer(t, fakeReplay{"g1": {
		Goal:       ReplayGoal{ID: "g1", Title: "Add sign-in", State: "done"},
		DurationMS: 9000,
		Frames:     []ReplayFrame{{AtMS: 0, Kind: "plan"}, {AtMS: 9000, Kind: "merged", Added: 12}},
	}})

	resp, body := do(t, "GET", base+"/api/goals/g1/replay", "view-token", "", true, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status %d: %s", resp.StatusCode, body)
	}
	var got ReplayView
	if err := json.Unmarshal([]byte(body), &got); err != nil || got.Goal.Title != "Add sign-in" || len(got.Frames) != 2 || got.Frames[1].Added != 12 {
		t.Errorf("replay = %+v (%v)", got, err)
	}

	if resp, _ := do(t, "GET", base+"/api/goals/g1/replay", "", "", true, nil); resp.StatusCode != http.StatusUnauthorized {
		t.Errorf("a stranger got status %d, want 401", resp.StatusCode)
	}
}

func TestAnUnknownGoalHasNoReplayAndAServerWithoutOneSaysSo(t *testing.T) {
	base := startReplayServer(t, fakeReplay{})
	if resp, _ := do(t, "GET", base+"/api/goals/nope/replay", "view-token", "", true, nil); resp.StatusCode != http.StatusNotFound {
		t.Errorf("unknown goal: status %d, want 404", resp.StatusCode)
	}
	off := startReplayServer(t, nil)
	if resp, _ := do(t, "GET", off+"/api/goals/g1/replay", "view-token", "", true, nil); resp.StatusCode != http.StatusNotImplemented {
		t.Errorf("no feed: status %d, want 501", resp.StatusCode)
	}
}

func TestThePageHasAReplayPlayerWithThreeSpeeds(t *testing.T) {
	t.Skip("the page is being rebuilt as the app; this check is ported when its view lands")
	srv := startTestServer(t, fakeProvider{})
	_, body := get(t, "http://"+srv.Addr()+"/")
	for _, want := range []string{`id="replay"`, `id="replayBody"`, "Replay build", "api/goals/", "/replay", "SPEEDS = [1, 5, 20]"} {
		if !strings.Contains(body, want) {
			t.Errorf("the page is missing %q", want)
		}
	}
}
