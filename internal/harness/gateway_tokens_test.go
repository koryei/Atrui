package harness

import "testing"

// refusal is the answer of a server that does not know the parameter we sent.
func refusal(message string) scripted {
	return scripted{status: 400, body: map[string]any{"error": map[string]any{"message": message}}}
}

func TestGatewayAsksForMaxCompletionTokensFirst(t *testing.T) {
	api := newFakeAPI(t, answer("done"))
	req, _ := gatewayRequest(t, api, &fakeMeter{})
	runGateway(t, req)

	first := api.requests()[0]
	if first.MaxCompletionTokens != DefaultLimits.MaxCompletionTokens || first.MaxTokens != 0 {
		t.Errorf("first request: max_completion_tokens %d, max_tokens %d; want only the new name", first.MaxCompletionTokens, first.MaxTokens)
	}
}

func TestGatewayFallsBackToMaxTokensOnceAndRemembersIt(t *testing.T) {
	api := newFakeAPI(t, append([]scripted{
		refusal("Unrecognized request argument supplied: max_completion_tokens"),
	}, finishedWork("done")...)...)
	meter := &fakeMeter{}
	req, _ := gatewayRequest(t, api, meter)

	res := runGateway(t, req)
	if !res.Success {
		t.Fatalf("the run should succeed after the fallback: %+v", res)
	}
	seen := api.requests()
	if len(seen) != 4 {
		t.Fatalf("%d requests sent, want 4 (the refused one, its repeat, then the check and the closing words)", len(seen))
	}
	if seen[0].MaxCompletionTokens == 0 || seen[0].MaxTokens != 0 {
		t.Errorf("first attempt = %+v, want max_completion_tokens only", seen[0])
	}
	if seen[1].MaxTokens != DefaultLimits.MaxCompletionTokens || seen[1].MaxCompletionTokens != 0 {
		t.Errorf("repeat = max_tokens %d, max_completion_tokens %d; want max_tokens only", seen[1].MaxTokens, seen[1].MaxCompletionTokens)
	}
	// The refused request and its repeat are one logical request: reserved and
	// paid for once, so the three real requests are the only ones on the meter.
	if meter.reserved != 3 || meter.settled != 3 || meter.cancelled != 0 {
		t.Errorf("meter: reserved %d, settled %d, cancelled %d; want 3, 3, 0", meter.reserved, meter.settled, meter.cancelled)
	}

	// The next run against the same server starts with the name that worked.
	req2, _ := gatewayRequest(t, api, &fakeMeter{})
	runGateway(t, req2)
	third := api.requests()[4] // the first request of the second run
	if third.MaxTokens == 0 || third.MaxCompletionTokens != 0 {
		t.Errorf("later request = %+v, want the remembered max_tokens straight away", third)
	}
}

func TestGatewayDoesNotRepeatForOtherProblems(t *testing.T) {
	for name, message := range map[string]string{
		"unrelated 400":             "This model's maximum context length is 8192 tokens.",
		"a value that is too large": "max_completion_tokens must be at most 4096",
	} {
		api := newFakeAPI(t, refusal(message), answer("never reached"))
		req, _ := gatewayRequest(t, api, &fakeMeter{})
		res := runGateway(t, req)
		if res.Success {
			t.Errorf("%s: the run should fail", name)
		}
		if n := len(api.requests()); n != 1 {
			t.Errorf("%s: %d requests sent, want 1 (a repeat would not help)", name, n)
		}
	}
}

func TestGatewayGivesUpWhenBothNamesAreRefused(t *testing.T) {
	api := newFakeAPI(t,
		refusal("Unsupported parameter: max_completion_tokens"),
		refusal("Unsupported parameter: max_tokens"),
	)
	meter := &fakeMeter{}
	req, _ := gatewayRequest(t, api, meter)

	res := runGateway(t, req)
	if res.Success || len(api.requests()) != 2 {
		t.Errorf("success %v after %d requests; want a failure after exactly 2", res.Success, len(api.requests()))
	}
	if meter.settled != 0 || meter.committed > 1e-12 {
		t.Errorf("a refused request must not be charged: settled %d, committed $%v", meter.settled, meter.committed)
	}
}

func TestReasoningEffortIsSentOnlyWhenSet(t *testing.T) {
	api := newFakeAPI(t, append(finishedWork("done"), finishedWork("done")...)...)
	req, _ := gatewayRequest(t, api, &fakeMeter{})
	runGateway(t, req)
	req.Reasoning = "high"
	runGateway(t, req)
	seen := api.requests()
	// Each run sends three requests; the first of each shows the setting.
	if seen[0].ReasoningEffort != "" || seen[3].ReasoningEffort != "high" {
		t.Fatalf("reasoning efforts sent = %q, %q", seen[0].ReasoningEffort, seen[3].ReasoningEffort)
	}
}
