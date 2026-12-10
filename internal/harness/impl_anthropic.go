package harness

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

const anthropicVersion = "2023-06-01"

// anthropicAdapter is the built-in agent for the native Anthropic Messages API
// (POST /v1/messages). It uses the same safe toolbox and spending controls as
// the OpenAI gateway, translated to Anthropic's message and tool format.
type anthropicAdapter struct {
	client *http.Client
}

func newAnthropicAdapter() anthropicAdapter {
	return anthropicAdapter{
		client: &http.Client{
			Timeout: 3 * time.Minute,
			// Never follow redirects so x-api-key is only sent to the configured host.
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
	}
}

func (anthropicAdapter) Agent() Agent { return AgentAnthropic }

func (a anthropicAdapter) Execute(ctx context.Context, req Request) (Result, error) {
	started := time.Now()
	run, err := newAnthropicRun(a.client, req)
	if err != nil {
		return Result{}, fmt.Errorf("%w: %v", ErrInvalidRequest, err)
	}
	res, err := run.loop(ctx)
	res.Duration = time.Since(started)
	return res, err
}

// Ask implements Asker for Anthropic: one /v1/messages request without tools,
// paid for through the question's Meter.
func (a anthropicAdapter) Ask(ctx context.Context, q Question) (Answer, error) {
	if q.Meter == nil {
		return Answer{}, fmt.Errorf("%w: a meter is required", ErrInvalidRequest)
	}
	if err := checkEndpoint(q.Endpoint); err != nil {
		return Answer{}, fmt.Errorf("%w: %v", ErrInvalidRequest, err)
	}
	maxTokens := q.MaxAnswerTokens
	if maxTokens <= 0 {
		maxTokens = defaultAskTokens
	}
	msgs := []anthropicMessage{
		{Role: "user", Content: []anthropicBlock{{Type: "text", Text: askPrompt(q)}}},
	}
	promptTokens := anthropicConversationTokens(askInstructions, msgs, 0)
	reservation, err := q.Meter.Reserve(promptTokens, maxTokens)
	switch {
	case errors.Is(err, ErrBudgetExhausted):
		return Answer{BudgetExhausted: true}, nil
	case err != nil:
		return Answer{}, fmt.Errorf("reserve budget: %w", err)
	}

	client := &anthropicClient{http: a.client, endpoint: q.Endpoint, key: q.APIKey}
	reply, err := client.complete(ctx, anthropicRequest{
		Model:     q.Model,
		MaxTokens: maxTokens,
		System:    askInstructions,
		Messages:  msgs,
	})
	if err != nil {
		reservation.Cancel()
		var api *apiError
		if errors.As(err, &api) && api.RateLimited {
			return Answer{RateLimited: true}, nil
		}
		return Answer{}, err
	}
	cost, err := reservation.Settle(reply.Usage)
	if err != nil {
		return Answer{}, fmt.Errorf("record spending: %w", err)
	}
	return Answer{Text: strings.TrimSpace(reply.text()), Usage: reply.Usage, CostUSD: cost}, nil
}

type anthropicRun struct {
	req         Request
	client      *anthropicClient
	limits      Limits
	tools       *toolbox
	toolDefs    []anthropicTool
	toolsTokens int
	system      string
	msgs        []anthropicMessage

	usage     Usage
	costUSD   float64
	requests  int
	toolTurns int
	log       strings.Builder
}

func newAnthropicRun(httpClient *http.Client, req Request) (*anthropicRun, error) {
	limits := req.Limits.withDefaults()
	if limits.MaxCompletionTokens >= limits.MaxContextTokens {
		return nil, errors.New("the completion allowance must be smaller than the context limit")
	}
	tools := newToolbox(req.WorkDir, req.FileScope, req.Check).withGate(req.TestGate).withProgress(req.OnProgress)
	specs := tools.specs()
	toolDefs := make([]anthropicTool, 0, len(specs))
	for _, s := range specs {
		toolDefs = append(toolDefs, anthropicTool{
			Name:        s.Function.Name,
			Description: s.Function.Description,
			InputSchema: s.Function.Parameters,
		})
	}
	toolsTokens := estimateTokens(fmt.Sprint(toolDefs))
	system, user, err := buildAnthropicPrompt(req, toolsTokens, limits)
	if err != nil {
		return nil, err
	}
	return &anthropicRun{
		req:         req,
		client:      &anthropicClient{http: httpClient, endpoint: req.Endpoint, key: req.APIKey},
		limits:      limits,
		tools:       tools,
		toolDefs:    toolDefs,
		toolsTokens: toolsTokens,
		system:      system,
		msgs: []anthropicMessage{
			{Role: "user", Content: []anthropicBlock{{Type: "text", Text: user}}},
		},
	}, nil
}

func buildAnthropicPrompt(req Request, toolsTokens int, lim Limits) (system, user string, err error) {
	budget := lim.MaxContextTokens - lim.MaxCompletionTokens
	user = req.Prompt
	if len(req.FileScope) > 0 {
		user += "\n\nFiles you may change: " + strings.Join(req.FileScope, ", ")
	}
	system = gatewaySystemPrompt
	if req.SystemPrefix != "" {
		system = req.SystemPrefix
	}
	msgs := []anthropicMessage{{Role: "user", Content: []anthropicBlock{{Type: "text", Text: user}}}}
	used := anthropicConversationTokens(system, msgs, toolsTokens)
	room := budget - used - roomForWork
	if room <= 0 {
		return "", "", fmt.Errorf("the ticket is too long to send: about %d tokens against a limit of %d per request", used, budget)
	}
	if req.SystemPrefix == "" {
		if spec := specSummary(req.WorkDir, min(maxSpecBytes, room*bytesPerToken)); spec != "" {
			user += "\n\nProject spec (summary):\n" + spec
		}
	}
	return system, user, nil
}

func (r *anthropicRun) loop(ctx context.Context) (Result, error) {
	budget := r.limits.MaxContextTokens - r.limits.MaxCompletionTokens
	for {
		if err := ctx.Err(); err != nil {
			return r.interrupted(err)
		}
		used := anthropicConversationTokens(r.system, r.msgs, r.toolsTokens)
		if used > budget {
			return r.failure(fmt.Errorf("%w (about %d tokens, limit %d); the ticket should be split into smaller ones", errContextFull, used, budget).Error()), nil
		}

		reservation, err := r.req.Meter.Reserve(used, r.limits.MaxCompletionTokens)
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

		reply, err := r.client.complete(ctx, anthropicRequest{
			Model:     r.req.Model,
			MaxTokens: r.limits.MaxCompletionTokens,
			System:    r.system,
			Messages:  r.msgs,
			Tools:     r.toolDefs,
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
		r.msgs = append(r.msgs, anthropicMessage{Role: "assistant", Content: reply.Content})

		if r.costUSD > r.limits.MaxCostUSD {
			return r.tripped("cost", fmt.Sprintf("this run has spent $%.4f, over its $%.2f limit", r.costUSD, r.limits.MaxCostUSD)), nil
		}
		calls := reply.toolCalls()
		if len(calls) == 0 {
			return r.finished(reply.text()), nil
		}
		r.toolTurns++
		if r.toolTurns > r.limits.MaxTurns {
			return r.tripped("turns", fmt.Sprintf("the agent used %d tool turns without finishing (limit %d)", r.toolTurns, r.limits.MaxTurns)), nil
		}
		r.runTools(ctx, calls)
	}
}

func (r *anthropicRun) runTools(ctx context.Context, calls []anthropicBlock) {
	budget := maxTurnToolBytes
	results := make([]anthropicBlock, 0, len(calls))
	for i, call := range calls {
		var out string
		switch {
		case i >= maxToolCallsPerTurn:
			out = fmt.Sprintf("%sat most %d tool calls per turn", toolErrorPrefix, maxToolCallsPerTurn)
		case budget <= 0:
			out = toolErrorPrefix + "the output limit for this turn was reached; ask again next turn"
		default:
			args := strings.TrimSpace(string(call.Input))
			if args == "" {
				args = "{}"
			}
			out = r.tools.call(ctx, call.Name, args)
			out = cutUTF8(out, min(budget, maxToolMessageBytes))
			budget -= len(out)
		}
		fmt.Fprintf(&r.log, "turn %d: %s %s\n", r.requests, call.Name, firstLine(out))
		outCopy := out
		results = append(results, anthropicBlock{
			Type:        "tool_result",
			ToolUseID:   call.ID,
			ToolContent: &outCopy,
		})
	}
	r.msgs = append(r.msgs, anthropicMessage{Role: "user", Content: results})
}

func (r *anthropicRun) result(summary string) Result {
	exits := r.tools.checkExits()
	return Result{
		Summary: summary, Output: r.log.String(), Usage: r.usage, CostUSD: r.costUSD, Turns: r.requests, ExitCode: 0,
		CheckExits: exits, FailedCheck: unresolvedCheck(exits),
	}
}

func (r *anthropicRun) finished(finalText string) Result {
	summary := "anthropic agent finished"
	if strings.TrimSpace(finalText) != "" {
		summary = firstLine(strings.TrimSpace(finalText))
	}
	res := r.result(summary)
	res.Success = true
	return res
}

func (r *anthropicRun) failure(summary string) Result {
	res := r.result(summary)
	res.ExitCode = 1
	return res
}

func (r *anthropicRun) tripped(limit, why string) Result {
	res := r.failure("stopped by the safety limit: " + why)
	res.Tripped = limit
	return res
}

func (r *anthropicRun) requestFailed(ctx context.Context, err error) (Result, error) {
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
			api.Status == http.StatusGatewayTimeout || api.Status == 529:
			res.Unavailable, res.RetryAfter = true, api.RetryAfter
		}
		return res, nil
	}
	return r.failure("could not reach the API: " + err.Error()), nil
}

func (r *anthropicRun) interrupted(err error) (Result, error) {
	if errors.Is(err, context.DeadlineExceeded) {
		return r.failure("the run timed out"), nil
	}
	return Result{}, err
}

func anthropicConversationTokens(system string, msgs []anthropicMessage, toolsTokens int) int {
	total := toolsTokens
	if system != "" {
		total += messageOverheadTokens + estimateTokens(system)
	}
	for _, m := range msgs {
		total += messageOverheadTokens
		for _, b := range m.Content {
			total += estimateTokens(b.Text) + estimateTokens(b.Name) + estimateTokens(string(b.Input))
			if b.ToolContent != nil {
				total += estimateTokens(*b.ToolContent)
			}
			if b.Type == "tool_use" || b.Type == "tool_result" {
				total += toolCallOverheadTokens
			}
		}
	}
	return total
}

type anthropicRequest struct {
	Model     string             `json:"model"`
	MaxTokens int                `json:"max_tokens"`
	System    string             `json:"system,omitempty"`
	Messages  []anthropicMessage `json:"messages"`
	Tools     []anthropicTool    `json:"tools,omitempty"`
}

type anthropicTool struct {
	Name        string         `json:"name"`
	Description string         `json:"description,omitempty"`
	InputSchema map[string]any `json:"input_schema"`
}

type anthropicMessage struct {
	Role    string           `json:"role"`
	Content []anthropicBlock `json:"content"`
}

type anthropicBlock struct {
	Type        string          `json:"type"`
	Text        string          `json:"text,omitempty"`
	ID          string          `json:"id,omitempty"`
	Name        string          `json:"name,omitempty"`
	Input       json.RawMessage `json:"input,omitempty"`
	ToolUseID   string          `json:"tool_use_id,omitempty"`
	ToolContent *string         `json:"content,omitempty"`
}

type anthropicResponse struct {
	Content []anthropicBlock `json:"content"`
	Usage   struct {
		InputTokens              int `json:"input_tokens"`
		CacheCreationInputTokens int `json:"cache_creation_input_tokens"`
		CacheReadInputTokens     int `json:"cache_read_input_tokens"`
		OutputTokens             int `json:"output_tokens"`
	} `json:"usage"`
	Error *struct {
		Message string `json:"message"`
	} `json:"error"`
}

type anthropicReply struct {
	Content []anthropicBlock
	Usage   Usage
}

func (r anthropicReply) text() string {
	var parts []string
	for _, b := range r.Content {
		if b.Type == "text" && b.Text != "" {
			parts = append(parts, b.Text)
		}
	}
	return strings.Join(parts, "\n")
}

func (r anthropicReply) toolCalls() []anthropicBlock {
	var out []anthropicBlock
	for _, b := range r.Content {
		if b.Type == "tool_use" {
			out = append(out, b)
		}
	}
	return out
}

type anthropicClient struct {
	http     *http.Client
	endpoint string
	key      string
}

func (c *anthropicClient) messagesURL() string {
	base := strings.TrimRight(c.endpoint, "/")
	if strings.HasSuffix(base, "/messages") {
		return base
	}
	return base + "/messages"
}

func (c *anthropicClient) complete(ctx context.Context, body anthropicRequest) (anthropicReply, error) {
	payload, err := json.Marshal(body)
	if err != nil {
		return anthropicReply{}, fmt.Errorf("encode request: %w", err)
	}
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, c.messagesURL(), bytes.NewReader(payload))
	if err != nil {
		return anthropicReply{}, c.scrub(err)
	}
	httpReq.Header.Set("x-api-key", c.key)
	httpReq.Header.Set("anthropic-version", anthropicVersion)
	httpReq.Header.Set("Content-Type", "application/json")

	resp, err := c.http.Do(httpReq)
	if err != nil {
		if ctx.Err() != nil {
			return anthropicReply{}, ctx.Err()
		}
		return anthropicReply{}, c.scrub(err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes))
	if err != nil {
		return anthropicReply{}, c.scrub(err)
	}

	var parsed anthropicResponse
	jsonErr := json.Unmarshal(raw, &parsed)

	if resp.StatusCode != http.StatusOK {
		return anthropicReply{}, &apiError{
			Status:      resp.StatusCode,
			RateLimited: resp.StatusCode == http.StatusTooManyRequests,
			RetryAfter:  parseRetryAfterHeader(resp.Header.Get("Retry-After"), time.Now()),
			Message:     c.failureText(parsed, raw),
		}
	}
	if jsonErr != nil || len(parsed.Content) == 0 {
		return anthropicReply{}, fmt.Errorf("the API sent an answer that could not be understood: %s", c.failureText(parsed, raw))
	}
	for i := range parsed.Content {
		if parsed.Content[i].Type == "tool_use" && len(bytes.TrimSpace(parsed.Content[i].Input)) == 0 {
			parsed.Content[i].Input = json.RawMessage(`{}`)
		}
	}
	cached := parsed.Usage.CacheReadInputTokens
	prompt := parsed.Usage.InputTokens + parsed.Usage.CacheCreationInputTokens + cached
	return anthropicReply{
		Content: parsed.Content,
		Usage: Usage{
			PromptTokens:     prompt,
			CompletionTokens: parsed.Usage.OutputTokens,
			CachedTokens:     min(cached, prompt),
		},
	}, nil
}

func (c *anthropicClient) failureText(parsed anthropicResponse, raw []byte) string {
	msg := strings.TrimSpace(string(raw))
	if parsed.Error != nil && parsed.Error.Message != "" {
		msg = parsed.Error.Message
	}
	if len(msg) > 300 {
		msg = msg[:300] + "..."
	}
	return c.redact(msg)
}

func (c *anthropicClient) scrub(err error) error { return errors.New(c.redact(err.Error())) }

func (c *anthropicClient) redact(s string) string {
	if c.key == "" {
		return s
	}
	return strings.ReplaceAll(s, c.key, "[key hidden]")
}
