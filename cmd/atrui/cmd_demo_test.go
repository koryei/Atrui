package main

// The demo is proved over HTTP, without a browser: the same server `atrui demo`
// runs is started on a port the computer picks, and each of the app's real
// endpoints is asked the way the app asks it.

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/koryei/atrui/internal/web"
)

// startDemo runs the demo server on a free loopback port and returns its base
// address. Cancelling the context at the end of the test stops it.
func startDemo(t *testing.T) string {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	var out strings.Builder
	srv, err := serveDemo(ctx, "127.0.0.1:0", &out)
	if err != nil {
		t.Fatal(err)
	}
	// The address printed is what a person types, so it must be a real link.
	if !strings.Contains(out.String(), "http://") {
		t.Errorf("the demo did not print a dashboard link: %q", out.String())
	}
	return "http://" + srv.Addr()
}

func demoGet(t *testing.T, url string) (int, string) {
	t.Helper()
	resp, err := http.Get(url)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(body)
}

func demoPost(t *testing.T, url, body string) (int, string) {
	t.Helper()
	resp, err := http.Post(url, "application/json", strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	answer, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(answer)
}

// demoFirstLine opens a stream and reads its first line, then drops the
// connection. Both streams send a whole frame immediately, so this never waits.
func demoFirstLine(t *testing.T, url string) string {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	t.Cleanup(cancel)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { resp.Body.Close() })
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("%s: %d", url, resp.StatusCode)
	}
	// The status frame is many kilobytes, more than a default reader holds.
	line, err := bufio.NewReaderSize(resp.Body, 1<<20).ReadString('\n')
	if err != nil {
		t.Fatal(err)
	}
	return line
}

func TestDemoStatusIsABelievableBadDay(t *testing.T) {
	base := startDemo(t)

	code, body := demoGet(t, base+"/api/status")
	if code != http.StatusOK {
		t.Fatalf("status %d: %s", code, body)
	}
	var status web.Status
	if err := json.Unmarshal([]byte(body), &status); err != nil {
		t.Fatal(err)
	}

	if len(status.Threads) != 4 {
		t.Errorf("%d goals, want 4", len(status.Threads))
	}
	// One goal is finished, so the ship, rollback and replay controls can be
	// seen in the demo as well as the ones for a goal still running.
	var done *web.ThreadView
	for i := range status.Threads {
		if status.Threads[i].State == "done" {
			done = &status.Threads[i]
		}
	}
	if done == nil {
		t.Fatal("no goal is finished")
	}
	if !done.CanShip || !done.CanRollback || done.Frames == 0 || done.ShipURL == "" {
		t.Errorf("the finished goal does not offer everything it can: ship %v rollback %v frames %d ship url %q",
			done.CanShip, done.CanRollback, done.Frames, done.ShipURL)
	}
	var needs *web.ThreadView
	for i := range status.Threads {
		if status.Threads[i].State == "needs you" {
			needs = &status.Threads[i]
		}
	}
	if needs == nil {
		t.Fatal("no goal is waiting for a person")
	}
	// A long reason, not a label: several sentences and the decision itself.
	if !strings.Contains(needs.NeedsYou, "Only you can decide") || len(needs.NeedsYou) < 200 {
		t.Errorf("the needs-you reason is not the whole story: %q", needs.NeedsYou)
	}
	if len(needs.Checks) == 0 {
		t.Error("a goal only a person can finish has nothing for them to check")
	}

	if len(status.Projects) != 2 {
		t.Errorf("%d projects, want 2", len(status.Projects))
	}
	if len(status.Swarm.Agents) < 2 || status.Swarm.Orchestrator.Name == "" {
		t.Errorf("the swarm is not alive: %d agents, orchestrator %q", len(status.Swarm.Agents), status.Swarm.Orchestrator.Name)
	}
	if status.KPIs == nil || status.IPC == nil {
		t.Error("the scorecard or the socket speed is missing")
	}
	// The baseline recovery card offers both ways out, so both must be here.
	if status.Recovery == nil || status.Recovery.Message == "" || status.Recovery.Detail == "" || status.Recovery.BuildCmd == "" {
		t.Errorf("the recovery card is incomplete: %+v", status.Recovery)
	}
	if status.UpdateAvailable != "" {
		t.Errorf("the demo offers an update (%q); it must be quiet", status.UpdateAvailable)
	}

	// Every kind of feed line the page draws has to be in the sample.
	kinds := map[string]bool{}
	for _, line := range status.Activity {
		kinds[line.Kind] = true
	}
	for _, kind := range []string{"plan", "work", "done", "problem", "info"} {
		if !kinds[kind] {
			t.Errorf("the feed has no %q line", kind)
		}
	}
}

func TestDemoDiffIsRealAndMultiFile(t *testing.T) {
	base := startDemo(t)

	code, body := demoGet(t, base+"/api/diff?sha="+demoCommit)
	if code != http.StatusOK {
		t.Fatalf("diff %d: %s", code, body)
	}
	if files := strings.Count(body, "diff --git"); files < 2 {
		t.Errorf("the diff has %d files, want more than one:\n%s", files, body)
	}
	if !strings.Contains(body, "+++ b/cmd/atrui/upload.go") || !strings.Contains(body, "@@") {
		t.Errorf("the diff is not unified diff text:\n%s", body)
	}

	// The short id in the feed opens the same change.
	_, shortBody := demoGet(t, base+"/api/diff?sha="+demoCommit[:7])
	if shortBody != body {
		t.Error("the short commit id does not open the same diff as the full one")
	}
}

func TestDemoReplayAndSafetyControlsAnswer(t *testing.T) {
	base := startDemo(t)

	code, body := demoGet(t, base+"/api/goals/"+demoDoneGoalID+"/replay")
	if code != http.StatusOK {
		t.Fatalf("replay %d: %s", code, body)
	}
	var view web.ReplayView
	if err := json.Unmarshal([]byte(body), &view); err != nil {
		t.Fatal(err)
	}
	if view.Goal.ID != demoDoneGoalID || len(view.Frames) == 0 || view.DurationMS == 0 {
		t.Errorf("the replay is empty: goal %q, %d frames, %d ms", view.Goal.ID, len(view.Frames), view.DurationMS)
	}

	if code, _ := demoGet(t, base+"/api/goals/no-such-goal/replay"); code != http.StatusNotFound {
		t.Errorf("an unknown goal's replay answered %d, want 404", code)
	}

	for _, action := range []string{"ship", "rollback"} {
		code, body := demoPost(t, base+"/api/goals/"+demoDoneGoalID+"/"+action, "{}")
		if code != http.StatusOK || !strings.Contains(body, "demo") {
			t.Errorf("%s answered %d: %s", action, code, body)
		}
	}
	if code, _ := demoPost(t, base+"/api/goals/no-such-goal/ship", "{}"); code != http.StatusNotFound {
		t.Errorf("shipping an unknown goal answered %d, want 404", code)
	}
}

func TestDemoSayAnswersQuestionsAndStartsGoals(t *testing.T) {
	base := startDemo(t)

	code, body := demoPost(t, base+"/api/say", `{"text":"what is happening?"}`)
	if code != http.StatusOK {
		t.Fatalf("say %d: %s", code, body)
	}
	var question web.SayResult
	if err := json.Unmarshal([]byte(body), &question); err != nil {
		t.Fatal(err)
	}
	if question.Answer == "" {
		t.Error("a question got no answer")
	}
	if question.GoalID != "" {
		t.Errorf("a question started goal %q", question.GoalID)
	}

	code, body = demoPost(t, base+"/api/say", `{"text":"add a retry to the uploader"}`)
	if code != http.StatusOK {
		t.Fatalf("say %d: %s", code, body)
	}
	var request web.SayResult
	if err := json.Unmarshal([]byte(body), &request); err != nil {
		t.Fatal(err)
	}
	if request.GoalID == "" {
		t.Errorf("a build request started no goal: %+v", request)
	}
	if !strings.Contains(request.Answer, "Planning") {
		t.Errorf("the answer does not read like the daemon's: %q", request.Answer)
	}
}

func TestDemoStreamsSendAFrame(t *testing.T) {
	base := startDemo(t)

	line := demoFirstLine(t, base+"/api/stream")
	if !strings.HasPrefix(line, "data: ") {
		t.Fatalf("the status stream's first line is %q", line)
	}
	var status web.Status
	if err := json.Unmarshal([]byte(strings.TrimPrefix(line, "data: ")), &status); err != nil {
		t.Fatalf("the frame is not a whole status: %v", err)
	}
	if len(status.Threads) == 0 {
		t.Error("the streamed picture is empty")
	}

	if line := demoFirstLine(t, base+"/api/swarm/stream"); !strings.HasPrefix(line, "event: swarm") {
		t.Errorf("the swarm stream's first line is %q", line)
	}
}
