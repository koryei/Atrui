package harness

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

// These tests cover what happens when AgentRun answers in unexpected ways: an
// agent id of its own, a "not found" for the agent, and "cannot answer right
// now" (502, 503, 504) for a moment or for good.

func unavailable(retryAfterMS int) (int, any) {
	return 503, errorBody("unavailable", "AgentRun cloud cannot answer right now", retryAfterMS)
}

// ---- the agent id -------------------------------------------------------

func TestAgentRunStartsTheRunOnTheAgentIdTheServerReturned(t *testing.T) {
	f := newFakeAgentRun(t)
	f.mintAgentIDs = true

	res := mustRun(t, quickAdapter(), agentRunRequest(f, newRunMeter(t, 5), ticketFolder(t)))

	if !res.Success {
		t.Fatalf("the run should work on the server's own agent id: %s", res.Summary)
	}
	f.snapshot(func() {
		want := "minted-" + definitionFor("particle/particle-1", testKey).ID
		if len(f.startedOn) != 1 || f.startedOn[0] != want {
			t.Errorf("runs were started on %v, want exactly %q (the id the server returned)", f.startedOn, want)
		}
	})
}

func TestAgentRunReadsBackTheIdOfAnAgentThatAlreadyExists(t *testing.T) {
	f := newFakeAgentRun(t)
	f.mintAgentIDs = true
	asked := definitionFor("particle/particle-1", testKey).ID
	f.agents["minted-"+asked], f.agentAskedFor[asked] = true, "minted-"+asked

	res := mustRun(t, quickAdapter(), agentRunRequest(f, newRunMeter(t, 5), ticketFolder(t)))

	if !res.Success {
		t.Fatalf("an agent that already exists should be found by its real id: %s", res.Summary)
	}
	f.snapshot(func() {
		if len(f.startedOn) != 1 || f.startedOn[0] != "minted-"+asked {
			t.Errorf("runs were started on %v, want the existing agent's real id", f.startedOn)
		}
	})
}

func TestAgentRunLooksTheAgentUpAgainAfterANotFoundAtStart(t *testing.T) {
	f := newFakeAgentRun(t)
	f.onStartRun = func(n int) (int, any) {
		if n == 1 {
			return 404, errorBody("not_found", "Nothing is at this path", 0)
		}
		return 0, nil
	}

	res := mustRun(t, quickAdapter(), agentRunRequest(f, newRunMeter(t, 5), ticketFolder(t)))

	if !res.Success {
		t.Fatalf("a single not_found at start should be recovered from: %s", res.Summary)
	}
	f.snapshot(func() {
		if len(f.startedOn) != 2 || f.agentCreates != 2 {
			t.Errorf("start attempts = %d, agent creations = %d, want 2 and 2 (look the agent up again, then retry)",
				len(f.startedOn), f.agentCreates)
		}
	})
}

func TestAgentRunNamesTheRouteWhenItIsNotFoundTwice(t *testing.T) {
	f := newFakeAgentRun(t)
	f.onStartRun = func(int) (int, any) { return 404, errorBody("not_found", "Nothing is at this path", 0) }

	res := mustRun(t, quickAdapter(), agentRunRequest(f, newRunMeter(t, 5), ticketFolder(t)))

	if res.Success || !strings.Contains(res.Summary, "POST /v2/agents/") || !strings.Contains(res.Summary, "/runs") {
		t.Errorf("summary = %q, want it to say which route answered 404", res.Summary)
	}
	f.snapshot(func() {
		if len(f.startedOn) != 2 {
			t.Errorf("start attempts = %d, want exactly 2 (no endless retry on 404)", len(f.startedOn))
		}
	})
}

// ---- outages ------------------------------------------------------------

func TestAgentRunRidesOutAShortOutage(t *testing.T) {
	for _, status := range []int{502, 503, 504} {
		t.Run(strconv.Itoa(status), func(t *testing.T) {
			f := newFakeAgentRun(t)
			f.onStartRun = func(n int) (int, any) {
				if n <= 2 {
					return status, errorBody("unavailable", "cannot answer right now", 0)
				}
				return 0, nil
			}
			meter := newRunMeter(t, 5)

			res := mustRun(t, quickAdapter(), agentRunRequest(f, meter, ticketFolder(t)))

			if !res.Success || res.Unavailable {
				t.Fatalf("two %d answers should be ridden out: %+v", status, res)
			}
			f.snapshot(func() {
				if len(f.runBodies) != 3 {
					t.Errorf("start attempts = %d, want 3 (two refused, one accepted)", len(f.runBodies))
				}
			})
		})
	}
}

func TestAgentRunReportsALongOutageAsUnavailableAndReturnsTheMoney(t *testing.T) {
	f := newFakeAgentRun(t)
	f.onStartRun = func(int) (int, any) { return unavailable(0) }
	meter := newRunMeter(t, 5)

	res := mustRun(t, quickAdapter(), agentRunRequest(f, meter, ticketFolder(t)))

	if res.Success || !res.Unavailable || res.RateLimited {
		t.Errorf("result = %+v, want an outage and not a rate limit", res)
	}
	f.snapshot(func() {
		if len(f.runBodies) != 4 {
			t.Errorf("start attempts = %d, want 4 (the first try and three repeats)", len(f.runBodies))
		}
	})
	if meter.cancelled != 1 || len(meter.settled) != 0 || meter.room != 5 {
		t.Errorf("cancelled = %d, settled = %v, room = %v: nothing ran, so nothing should be spent",
			meter.cancelled, meter.settled, meter.room)
	}
}

func TestAgentRunWaitsAsLongAsAgentRunAsksDuringAnOutage(t *testing.T) {
	f := newFakeAgentRun(t)
	f.onStartRun = func(n int) (int, any) {
		if n == 1 {
			return unavailable(120)
		}
		return 0, nil
	}
	a := quickAdapter()
	a.retry.max = time.Second

	started := time.Now()
	res := mustRun(t, a, agentRunRequest(f, newRunMeter(t, 5), ticketFolder(t)))

	if !res.Success {
		t.Fatalf("the run should succeed after the pause: %s", res.Summary)
	}
	if took := time.Since(started); took < 100*time.Millisecond {
		t.Errorf("took %v: the 120 ms AgentRun asked for was not waited", took)
	}
}

func TestAgentRunStopsWaitingOutAnOutageWhenShutDown(t *testing.T) {
	f := newFakeAgentRun(t)
	f.onStartRun = func(int) (int, any) { return unavailable(0) }
	a := quickAdapter()
	a.retry = retryPolicy{retries: 3, base: time.Hour, max: time.Hour}
	ctx, cancel := context.WithCancel(context.Background())
	time.AfterFunc(100*time.Millisecond, cancel)

	started := time.Now()
	_, err := NewWith(a).ExecuteTicket(ctx, agentRunRequest(f, newRunMeter(t, 5), ticketFolder(t)))

	if !errors.Is(err, context.Canceled) {
		t.Errorf("error = %v, want the shutdown to be passed up", err)
	}
	if took := time.Since(started); took > 2*time.Second {
		t.Errorf("took %v: a shutdown must not sit out an hour-long pause", took)
	}
}

func TestAgentRunDoesNotRepeatARateLimit(t *testing.T) {
	f := newFakeAgentRun(t)
	f.onStartRun = func(int) (int, any) { return 429, errorBody("rate_limited", "slow down", 250) }

	mustRun(t, quickAdapter(), agentRunRequest(f, newRunMeter(t, 5), ticketFolder(t)))

	f.snapshot(func() {
		if len(f.runBodies) != 1 {
			t.Errorf("start attempts = %d, want 1: a 429 must reach the caller at once", len(f.runBodies))
		}
	})
}

// ---- files when the upload service is down ------------------------------

func TestAgentRunSendsFilesInsideTheRunWhenUploadsAreDown(t *testing.T) {
	f := newFakeAgentRun(t)
	f.onReserveFile = func(int) (int, any) { return unavailable(0) }
	dir := ticketFolder(t)

	res := mustRun(t, quickAdapter(), agentRunRequest(f, newRunMeter(t, 5), dir))

	if !res.Success {
		t.Fatalf("a ticket should not be lost because /files is down: %s", res.Summary)
	}
	f.snapshot(func() {
		if len(f.runBodies) != 1 {
			t.Fatalf("runs started = %d, want 1", len(f.runBodies))
		}
		body := f.runBodies[0]
		if ids, _ := body["file_ids"].([]any); len(ids) != 0 {
			t.Errorf("file_ids = %v, want none when uploads failed", ids)
		}
		input, _ := body["input"].(map[string]any)
		content, _ := input["content"].(string)
		if !strings.Contains(content, "File greeting.txt:") || !strings.Contains(content, readFile(t, filepath.Join(dir, "greeting.txt"))) {
			t.Errorf("the run's message does not carry the file's text:\n%s", content)
		}
		if strings.Contains(content, contextFileName+" holds") {
			t.Error("the message promises a context file that was not sent")
		}
	})
}

func TestAgentRunWaitsInsteadOfInliningFilesThatAreTooBig(t *testing.T) {
	f := newFakeAgentRun(t)
	f.onReserveFile = func(int) (int, any) { return unavailable(0) }
	dir := ticketFolder(t)
	big := strings.Repeat("x", maxInlineBytes+100) + "\n"
	if err := os.WriteFile(filepath.Join(dir, "greeting.txt"), []byte(big), 0o644); err != nil {
		t.Fatal(err)
	}
	meter := newRunMeter(t, 5)

	res := mustRun(t, quickAdapter(), agentRunRequest(f, meter, dir))

	if res.Success || !res.Unavailable {
		t.Errorf("result = %+v, want an outage: the files are too big to send any other way", res)
	}
	f.snapshot(func() {
		if len(f.runBodies) != 0 {
			t.Errorf("a run was started with truncated files")
		}
	})
	if meter.cancelled != 1 || meter.room != 5 {
		t.Errorf("cancelled = %d, room = %v: the reserved money should come back", meter.cancelled, meter.room)
	}
}

func TestInlineFilesAreFencedSoTheirOwnTextCannotEndTheFence(t *testing.T) {
	if got := fenceFor("plain text"); got != "```" {
		t.Errorf("fence for plain text = %q, want three backticks", got)
	}
	if got := fenceFor("a ````` b"); got != "``````" {
		t.Errorf("fence for text with five backticks = %q, want six", got)
	}
	out := inlineFiles(uploads{scoped: []projectFile{{rel: "a.md", data: []byte("```go\nx := 1\n```\n")}}})
	if !strings.Contains(out, "````\n```go\nx := 1\n```\n````") {
		t.Errorf("the file is not safely fenced:\n%s", out)
	}
}
