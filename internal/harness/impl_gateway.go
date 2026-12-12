package harness

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"
)

// gatewayAdapter is the built-in agent for OpenAI-compatible HTTP APIs. It runs
// a simple loop: ask the model, run the tools it asks for, show it the results,
// and repeat until it answers without asking for a tool.
//
// Two things keep it safe. Every request is paid for through the run's Meter,
// so the account's spending ceilings apply, and the Limits below act as a
// circuit breaker: a run that loops, or costs too much, is stopped on the spot
// instead of being left to burn money.
type gatewayAdapter struct {
	client *http.Client
}

func newGatewayAdapter() gatewayAdapter {
	return gatewayAdapter{client: noRedirectClient(10 * time.Minute)}
}

// noRedirectClient talks to a provider and never follows a redirect. The key
// that opens the account travels in the Authorization header of every call, and
// a redirect is the cheapest way to have that header sent to an address nobody
// intended: the provider's answer decides where the next request goes, so the
// answer is taken as final and a redirect becomes an error the caller reports.
func noRedirectClient(timeout time.Duration) *http.Client {
	return &http.Client{
		Timeout: timeout,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
}

func (gatewayAdapter) Agent() Agent { return AgentGateway }

// Per-turn caps on tool use, so one answer cannot flood the next request.
const (
	maxToolCallsPerTurn = 4
	maxTurnToolBytes    = 1_000_000

	// maxNudges is how many times a run that stopped too early is told to
	// carry on. It is small on purpose: a model that ignores three reminders
	// is not going to follow a fourth, and every reminder costs a request.
	maxNudges = 3
)

func (g gatewayAdapter) Execute(ctx context.Context, req Request) (Result, error) {
	started := time.Now()
	run, err := newGatewayRun(g.client, req)
	if err != nil {
		return Result{}, fmt.Errorf("%w: %v", ErrInvalidRequest, err)
	}
	res, err := run.loop(ctx)
	res.Duration = time.Since(started)
	return res, err
}

// withDefaults fills in any limit the request left at zero.
func (l Limits) withDefaults() Limits {
	d := DefaultLimits
	if l.MaxTurns > 0 {
		d.MaxTurns = l.MaxTurns
	}
	if l.MaxCostUSD > 0 {
		d.MaxCostUSD = l.MaxCostUSD
	}
	if l.MaxContextTokens > 0 {
		d.MaxContextTokens = l.MaxContextTokens
	}
	if l.MaxCompletionTokens > 0 {
		d.MaxCompletionTokens = l.MaxCompletionTokens
	}
	return d
}

// completer is one model call: send the conversation and get the answer.
// chatClient (OpenAI-compatible) and bedrockClient (Amazon Bedrock) both
// implement it; everything else in the loop is shared.
type completer interface {
	complete(ctx context.Context, body chatRequest) (chatReply, error)
}

// gatewayRun is the state of one ticket's run on the built-in agent loop,
// whichever protocol it talks.
type gatewayRun struct {
	req    Request
	client completer
	limits Limits
	tools  *toolbox
	specs  []toolSpec
	// toolsTokens is what describing the tools costs in every request.
	toolsTokens int
	msgs        []chatMessage

	usage     Usage
	costUSD   float64
	requests  int // requests sent
	toolTurns int // requests in which the model asked for tools
	nudges    int // reminders sent to a model that stopped too early
	log       strings.Builder
}

func newGatewayRun(httpClient *http.Client, req Request) (*gatewayRun, error) {
	return newRun(req, &chatClient{http: httpClient, endpoint: req.Endpoint, key: req.APIKey})
}

func newBedrockRun(httpClient *http.Client, req Request) (*gatewayRun, error) {
	client, err := newBedrockClient(httpClient, req)
	if err != nil {
		return nil, err
	}
	return newRun(req, client)
}

func newRun(req Request, client completer) (*gatewayRun, error) {
	limits := req.Limits.withDefaults()
	if limits.MaxCompletionTokens >= limits.MaxContextTokens {
		return nil, errors.New("the completion allowance must be smaller than the context limit")
	}
	r := &gatewayRun{
		req:    req,
		client: client,
		limits: limits,
		tools:  newToolbox(req.WorkDir, req.FileScope, req.Check).withGate(req.TestGate).withProgress(req.OnProgress),
	}
	r.specs = r.tools.specs()
	r.toolsTokens = estimateTokens(fmt.Sprint(r.specs))

	msgs, err := buildGatewayMessages(req, r.toolsTokens, limits)
	if err != nil {
		return nil, err
	}
	r.msgs = msgs
	return r, nil
}

func (r *gatewayRun) loop(ctx context.Context) (Result, error) {
	budget := r.limits.MaxContextTokens - r.limits.MaxCompletionTokens
	for {
		if err := ctx.Err(); err != nil {
			return r.interrupted(err)
		}
		if err := checkFits(r.msgs, r.toolsTokens, budget); err != nil {
			return r.failure(err.Error()), nil
		}

		// Ask permission to spend before sending anything.
		reservation, err := r.req.Meter.Reserve(conversationTokens(r.msgs, r.toolsTokens), r.limits.MaxCompletionTokens)
		switch {
		case errors.Is(err, ErrBudgetExhausted):
			res := r.failure("the account has no budget left for this request")
			res.BudgetExhausted = true
			return res, nil
		case err != nil:
			return Result{}, fmt.Errorf("reserve budget: %w", err)
		}
		if r.costUSD+reservation.MaxCostUSD() > r.limits.MaxCostUSD {
			reservation.Cancel()
			return r.tripped("cost", fmt.Sprintf("another request could take this run past its $%.2f limit (spent $%.4f so far)", r.limits.MaxCostUSD, r.costUSD)), nil
		}

		reply, err := r.client.complete(ctx, chatRequest{
			Model: r.req.Model, Messages: r.msgs, Tools: r.specs, ToolChoice: "auto", MaxAnswerTokens: r.limits.MaxCompletionTokens,
			PromptCacheKey: r.req.CacheKey, ReasoningEffort: r.req.Reasoning,
		})
		r.requests++
		if err != nil {
			reservation.Cancel()
			return r.requestFailed(ctx, err)
		}

		cost, err := reservation.Settle(reply.Usage)
		if err != nil {
			return Result{}, fmt.Errorf("record spending: %w", err)
		}
		r.usage.PromptTokens += reply.Usage.PromptTokens
		r.usage.CompletionTokens += reply.Usage.CompletionTokens
		r.usage.CachedTokens += reply.Usage.CachedTokens
		r.costUSD += cost
		r.msgs = append(r.msgs, reply.Message)

		if r.costUSD > r.limits.MaxCostUSD {
			return r.tripped("cost", fmt.Sprintf("this run has spent $%.4f, over its $%.2f limit", r.costUSD, r.limits.MaxCostUSD)), nil
		}
		if len(reply.Message.ToolCalls) == 0 {
			// A reply with no tool call ends the run. Models often send one
			// early, as a plan or a question, before anything is saved; the run
			// would then be thrown away ("nothing to commit") and paid for in
			// vain. Remind the model instead, a few times at most.
			if reminder := r.unfinishedWork(); reminder != "" && r.nudges < maxNudges {
				r.nudges++
				fmt.Fprintf(&r.log, "turn %d: reminder %d: %s\n", r.requests, r.nudges, firstLine(reminder))
				r.msgs = append(r.msgs, chatMessage{Role: "user", Content: text(reminder)})
				continue
			}
			return r.finished(reply.Message), nil
		}
		r.toolTurns++
		if r.toolTurns > r.limits.MaxTurns {
			return r.tripped("turns", fmt.Sprintf("the agent used %d tool turns without finishing (limit %d)", r.toolTurns, r.limits.MaxTurns)), nil
		}
		r.runTools(ctx, reply.Message.ToolCalls)
	}
}

// unfinishedWork says why the model should not stop yet, or "" when stopping
// is fine. The facts come from the toolbox (what was really written and how
// the checks really ended), not from what the model claims.
func (r *gatewayRun) unfinishedWork() string {
	switch {
	case r.tools.filesWritten() == 0:
		return "You have not written any file yet, so nothing would be saved and this run would be thrown away. Do not explain or plan: call write_file now with your first file."
	case r.tools.check == "":
		return ""
	case len(r.tools.checkExits()) == 0:
		return "You have not run the check yet. Call run_check now and fix whatever it reports."
	case unresolvedCheck(r.tools.checkExits()) != "":
		return "Your last check failed and was not fixed. Read its first error, fix exactly that, and call run_check again."
	}
	return ""
}

// runTools executes the model's tool calls and adds their answers to the
// conversation. Every call must be answered, or the next request is invalid.
func (r *gatewayRun) runTools(ctx context.Context, calls []toolCall) {
	budget := maxTurnToolBytes
	for i, call := range calls {
		var out string
		switch {
		case i >= maxToolCallsPerTurn:
			out = fmt.Sprintf("%sat most %d tool calls per turn", toolErrorPrefix, maxToolCallsPerTurn)
		case budget <= 0:
			out = toolErrorPrefix + "the output limit for this turn was reached; ask again next turn"
		default:
			out = r.tools.call(ctx, call.Function.Name, call.Function.Arguments)
			// Cut once, now: the message is never edited after it is added.
			out = cutUTF8(out, min(budget, maxToolMessageBytes))
			budget -= len(out)
		}
		fmt.Fprintf(&r.log, "turn %d: %s %s\n", r.requests, call.Function.Name, firstLine(out))
		r.msgs = append(r.msgs, chatMessage{Role: "tool", ToolCallID: call.ID, Content: text(out)})
	}
}

func firstLine(s string) string {
	line, _, _ := strings.Cut(s, "\n")
	return cutUTF8(line, 100)
}

// result fills in the totals every outcome reports, including the exit code
// of every check the agent ran (recorded by the toolbox, not by the model).
func (r *gatewayRun) result(summary string) Result {
	exits := r.tools.checkExits()
	return Result{
		Summary: summary, Output: r.log.String(), Usage: r.usage, CostUSD: r.costUSD, Turns: r.requests, ExitCode: 0,
		CheckExits: exits, FailedCheck: unresolvedCheck(exits),
	}
}

// unresolvedCheck describes the last check when it failed and no later check
// passed; otherwise it returns "".
func unresolvedCheck(exits []int) string {
	if len(exits) == 0 || exits[len(exits)-1] == 0 {
		return ""
	}
	last := exits[len(exits)-1]
	if last < 0 {
		return "the agent's last check could not finish"
	}
	return fmt.Sprintf("the agent's last check exited with code %d", last)
}

func (r *gatewayRun) finished(final chatMessage) Result {
	summary := "the agent finished without a closing message"
	if final.Content != nil && strings.TrimSpace(*final.Content) != "" {
		summary = firstLine(strings.TrimSpace(*final.Content))
	}
	res := r.result(summary)
	res.Success = true
	return res
}

func (r *gatewayRun) failure(summary string) Result {
	res := r.result(summary)
	res.ExitCode = 1
	return res
}

// tripped is the circuit breaker: the run was stopped by a safety limit.
func (r *gatewayRun) tripped(limit, why string) Result {
	res := r.failure("stopped by the safety limit: " + why)
	res.Tripped = limit
	return res
}

// requestFailed turns a failed request into the right outcome: a rate limit
// (move to another account), a timeout, or an ordinary failure.
func (r *gatewayRun) requestFailed(ctx context.Context, err error) (Result, error) {
	if ctx.Err() != nil {
		return r.interrupted(ctx.Err())
	}
	var api *apiError
	if errors.As(err, &api) {
		res := r.failure(api.Error())
		switch {
		case api.RateLimited:
			res.RateLimited, res.RetryAfter = true, api.RetryAfter
			res.Summary = "the API rate limit was hit (429)"
		case api.Status == http.StatusUnauthorized || api.Status == http.StatusForbidden:
			res.KeyRefused = true
		case api.Status == http.StatusBadGateway || api.Status == http.StatusServiceUnavailable ||
			api.Status == http.StatusGatewayTimeout:
			res.Unavailable, res.RetryAfter = true, api.RetryAfter
		}
		return res, nil
	}
	return r.failure("could not reach the API: " + err.Error()), nil
}

// interrupted handles a stopped context: a deadline is a failed run, while a
// cancellation means the daemon is shutting down and is passed up as an error.
func (r *gatewayRun) interrupted(err error) (Result, error) {
	if errors.Is(err, context.DeadlineExceeded) {
		return r.failure("the run timed out"), nil
	}
	return Result{}, err
}
