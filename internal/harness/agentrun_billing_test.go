package harness

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// Hosted AgentRun first shows a finished run's whole spending cap as "held",
// then settles to the real charge a little later. These tests check that Atrui
// books the settled figure and not the hold.

func runWithCost(state string, usd any) map[string]any {
	run := completedRun(0)
	run["cost"] = map[string]any{"usd": usd, "basis": "charge", "charge_state": state,
		"tokens": map[string]any{"input": 1000, "output": 200, "cache_read": 0, "cache_write": 0, "requests": 4}}
	return run
}

func TestAgentRunBooksTheSettledChargeNotTheHold(t *testing.T) {
	f := newFakeAgentRun(t)
	f.onPoll = func(n int) map[string]any {
		if n <= 2 {
			return runWithCost("held", 2) // the hold is the whole cap
		}
		return runWithCost("settled", 0.107144)
	}
	meter := newRunMeter(t, 5)

	res := mustRun(t, quickAdapter(), agentRunRequest(f, meter, ticketFolder(t)))

	if !res.Success {
		t.Fatalf("not successful: %s", res.Summary)
	}
	if !slices.Equal(meter.settled, []float64{0.107144}) || res.CostUSD != 0.107144 {
		t.Errorf("settled = %v, cost = %v, want the settled 0.107144 and not the 2 hold", meter.settled, res.CostUSD)
	}
}

func TestAgentRunBooksNothingWhenTheChargeIsReleased(t *testing.T) {
	f := newFakeAgentRun(t)
	f.onPoll = func(int) map[string]any { return runWithCost("released", nil) }
	meter := newRunMeter(t, 5)

	res := mustRun(t, quickAdapter(), agentRunRequest(f, meter, ticketFolder(t)))

	if !slices.Equal(meter.settled, []float64{0}) || res.CostUSD != 0 {
		t.Errorf("settled = %v, cost = %v, want 0: AgentRun released the hold", meter.settled, res.CostUSD)
	}
}

// The ticket must not wait for AgentRun to settle: the cap stays held and the
// run is parked, to be settled later from AgentRun's own figure.
func TestAgentRunParksTheCapWhenTheChargeIsStillHeld(t *testing.T) {
	f := newFakeAgentRun(t)
	f.onPoll = func(int) map[string]any { return runWithCost("held", 2) }
	meter := newRunMeter(t, 5)

	res := mustRun(t, quickAdapter(), agentRunRequest(f, meter, ticketFolder(t)))

	if len(meter.settled) != 0 || len(meter.parked) != 1 {
		t.Errorf("settled = %v, parked = %v, want nothing settled and the run parked", meter.settled, meter.parked)
	}
	for ref, held := range meter.parked {
		if ref == "" || held != 2 {
			t.Errorf("parked %q with %v, want a named run holding the full 2 cap", ref, held)
		}
	}
	if !res.ChargePending || res.CostUSD != 2 {
		t.Errorf("ChargePending = %v, cost = %v, want pending with the cap as the cost for now", res.ChargePending, res.CostUSD)
	}
	if !strings.HasPrefix(res.Summary, "AgentRun finished the ticket") {
		t.Errorf("summary = %q, want what the agent did first", res.Summary)
	}
	if !strings.HasSuffix(res.Summary, "until it settles]") || !strings.Contains(res.Summary, "[charge not settled after ") || !strings.Contains(res.Summary, "held") {
		t.Errorf("summary = %q, want the unsettled charge named last, with the state AgentRun showed", res.Summary)
	}
}

func TestAgentRunShowsWhatAgentRunSuggestsWhenARunFails(t *testing.T) {
	f := newFakeAgentRun(t)
	f.onPoll = func(int) map[string]any {
		run := workingRun()
		run["status"] = "failed"
		run["error"] = map[string]any{
			"code": "agent_not_runnable", "message": "The agent's install refused this run's request.",
			"retryable": false, "next_action": map[string]any{"type": "request", "hint": "reduce the number of files"},
		}
		run["cost"] = map[string]any{"usd": 0, "basis": "charge", "charge_state": "released"}
		return run
	}

	res := mustRun(t, quickAdapter(), agentRunRequest(f, newRunMeter(t, 5), ticketFolder(t)))

	if res.Success || !strings.Contains(res.Summary, "agent_not_runnable") || !strings.Contains(res.Summary, "reduce the number of files") {
		t.Errorf("summary = %q, want the error code and AgentRun's own advice", res.Summary)
	}
}

// ---- the file allowance -------------------------------------------------

func manyFiles(t *testing.T, n int) string {
	t.Helper()
	dir := t.TempDir()
	files := map[string]string{}
	for i := 1; i <= n; i++ {
		files[fmt.Sprintf("pkg/file_%02d.go", i)] = fmt.Sprintf("package pkg // %d\n", i)
	}
	files["README.md"] = "# project\n"
	writeTree(t, dir, files)
	return dir
}

func TestAgentRunNeverSendsMoreFilesThanTheServiceAllows(t *testing.T) {
	f := newFakeAgentRun(t)
	f.maxFiles = 5
	req := agentRunRequest(f, newRunMeter(t, 5), manyFiles(t, 30))
	req.FileScope = []string{"pkg/"}
	req.Prompt = "Change pkg/file_27.go to add a comment."

	res := mustRun(t, quickAdapter(), req)

	if !res.Success {
		t.Fatalf("not successful: %s", res.Summary)
	}
	f.snapshot(func() {
		if len(f.fileRequests) != 5 {
			t.Errorf("files sent = %d, want exactly the 5 the service allows (4 of the ticket's plus the context file)", len(f.fileRequests))
		}
		if _, sent := f.uploaded["pkg/file_27.go"]; !sent {
			t.Errorf("the file the ticket names was not sent; sent: %v", keys(f.uploaded))
		}
		input, _ := f.runBodies[0]["input"].(map[string]any)
		content, _ := input["content"].(string)
		if !strings.Contains(content, "could not be sent") || !strings.Contains(content, "pkg/file_30.go") {
			t.Errorf("the agent was not told which files were left out:\n%s", content)
		}
	})
}

func TestAgentRunKeepsToTwentyFilesWhenTheServiceCannotBeAsked(t *testing.T) {
	f := newFakeAgentRun(t) // no /capabilities route: the fake answers 404
	req := agentRunRequest(f, newRunMeter(t, 5), manyFiles(t, 30))
	req.FileScope = []string{"pkg/"}

	mustRun(t, quickAdapter(), req)

	f.snapshot(func() {
		if len(f.fileRequests) != 20 {
			t.Errorf("files sent = %d, want 20, the hosted service's known allowance", len(f.fileRequests))
		}
	})
}

func TestFilesTheAgentNeverSawAreNotOverwritten(t *testing.T) {
	f := newFakeAgentRun(t)
	f.outFiles = map[string]string{"pkg/seen.go": "package pkg // new\n", "pkg/unseen.go": "package pkg // blank\n"}
	dir := t.TempDir()
	writeTree(t, dir, map[string]string{"pkg/seen.go": "package pkg // old\n", "pkg/unseen.go": "package pkg // precious\n"})

	report, err := fetchChangesExcept(t.Context(), fetchClient(t, f), "run_1", dir, []string{"pkg/"}, []string{"pkg/unseen.go"}, 0, 0)

	must(t, err)
	if got := readFile(t, filepath.Join(dir, "pkg/unseen.go")); got != "package pkg // precious\n" {
		t.Errorf("a file the agent never saw was overwritten: %q", got)
	}
	if !slices.Equal(report.written, []string{"pkg/seen.go"}) || !slices.Equal(report.ignored, []string{"pkg/unseen.go"}) {
		t.Errorf("written = %v, ignored = %v", report.written, report.ignored)
	}
}

func TestFitToKeepsAPlaceForTheContextFile(t *testing.T) {
	up := uploads{context: []byte("ctx")}
	for _, n := range []string{"a.go", "b.go", "c.go"} {
		up.scoped = append(up.scoped, projectFile{rel: n, data: []byte("x")})
	}

	fitted := up.fitTo(3, "edit c.go")

	if len(fitted.scoped) != 2 || fitted.scoped[0].rel != "c.go" || !slices.Equal(fitted.unsent, []string{"b.go"}) {
		t.Errorf("scoped = %v, unsent = %v, want c.go (named in the ticket) first, then a.go; b.go left out", fitted.scoped, fitted.unsent)
	}
	if len(fitted.context) == 0 {
		t.Error("the context file was dropped although there was room for it")
	}
}

// AgentRun keeps its own copies of everything that was sent up under inputs/.
// They are not the agent's work and must not clutter the report.
func TestAgentRunsOwnCopiesOfTheInputsAreNotReportedAsIgnored(t *testing.T) {
	f := newFakeAgentRun(t)
	f.outFiles = map[string]string{
		"pkg/seen.go":             "package pkg // new\n",
		"inputs/pkg/seen.go":      "package pkg // old\n",
		"inputs/ATRUI_CONTEXT.md": "context\n",
		"elsewhere/other.go":      "package other\n",
	}
	dir := t.TempDir()
	writeTree(t, dir, map[string]string{"pkg/seen.go": "package pkg // old\n"})

	report, err := fetchChanges(t.Context(), fetchClient(t, f), "run_1", dir, []string{"pkg/"}, 0, 0)

	must(t, err)
	if !slices.Equal(report.ignored, []string{"elsewhere/other.go"}) {
		t.Errorf("ignored = %v, want only the file the agent really wrote outside its scope", report.ignored)
	}
}

// An agent that edits AgentRun's mirrored copy under inputs/ instead of the
// file itself still did the work: the change must come back as the real file,
// and an untouched copy must not be counted as anything.
func TestAnEditMadeToAnInputsCopyComesBackAsTheRealFile(t *testing.T) {
	f := newFakeAgentRun(t)
	f.outFiles = map[string]string{
		"inputs/pkg/edited.go":    "package pkg // edited by the agent\n",
		"inputs/pkg/untouched.go": "package pkg // same\n",
		"inputs/ATRUI_CONTEXT.md": "context\n",
		"inputs/other/outside.go": "package other\n",
	}
	dir := t.TempDir()
	writeTree(t, dir, map[string]string{
		"pkg/edited.go":    "package pkg // old\n",
		"pkg/untouched.go": "package pkg // same\n",
	})

	report, err := fetchChanges(t.Context(), fetchClient(t, f), "run_1", dir, []string{"pkg/"}, 0, 0)

	must(t, err)
	if !slices.Equal(report.written, []string{"pkg/edited.go"}) || report.unchanged != 0 || len(report.ignored) != 0 {
		t.Errorf("report = %s, want only pkg/edited.go written", report)
	}
	got, _ := os.ReadFile(filepath.Join(dir, "pkg/edited.go"))
	if string(got) != "package pkg // edited by the agent\n" {
		t.Errorf("pkg/edited.go = %q, want the agent's edit", got)
	}
}

// While the charge is held AgentRun may show no figure at all (null). The cap
// stays held then, and the log must say exactly what was seen.
func TestAgentRunExplainsAnUnknownHeldCharge(t *testing.T) {
	f := newFakeAgentRun(t)
	f.onPoll = func(int) map[string]any { return runWithCost("held", nil) }
	meter := newRunMeter(t, 5)

	res := mustRun(t, quickAdapter(), agentRunRequest(f, meter, ticketFolder(t)))

	if len(meter.parked) != 1 {
		t.Errorf("parked = %v, want the run parked with its cap", meter.parked)
	}
	if !strings.Contains(res.Summary, "[charge not settled after ") || !strings.Contains(res.Summary, "usd=null charge_state=held") {
		t.Errorf("summary = %q, want the unknown held charge spelled out", res.Summary)
	}
}

// CheckCharge is what settles a parked run later: it must call a held charge
// not final yet, and give the real figure (or zero for a release) once it is.
func TestCheckChargeReportsWhenAndWhatAgentRunSettled(t *testing.T) {
	cases := []struct {
		name      string
		run       map[string]any
		wantFinal bool
		wantUSD   float64
	}{
		{"still held", runWithCost("held", nil), false, 0},
		{"settled", runWithCost("settled", 0.059058), true, 0.059058},
		{"released", runWithCost("released", nil), true, 0},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := newFakeAgentRun(t)
			f.onPoll = func(int) map[string]any { return c.run }

			got, err := CheckCharge(t.Context(), f.endpoint(), testKey, "run_1")

			must(t, err)
			if got.Final != c.wantFinal || got.USD != c.wantUSD || got.Seen == "" {
				t.Errorf("charge = %+v, want final=%v usd=%v and a description", got, c.wantFinal, c.wantUSD)
			}
		})
	}
}
