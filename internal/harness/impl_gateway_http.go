package harness

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

// This file is the gateway's phone line: it sends one OpenAI-style "chat
// completion" request and reads the answer. It knows nothing about tickets,
// tools or money; those live in the other impl_gateway_*.go files.

// maxResponseBytes stops a misbehaving server from filling memory.
const maxResponseBytes = 16 << 20

// chatMessage is one message of the conversation. Content is a pointer so that
// an assistant message that only calls tools is sent with "content": null, as
// the protocol expects.
type chatMessage struct {
	Role       string     `json:"role"`
	Content    *string    `json:"content"`
	ToolCalls  []toolCall `json:"tool_calls,omitempty"`
	ToolCallID string     `json:"tool_call_id,omitempty"`
}

func text(s string) *string { return &s }

// toolCall is the model asking us to run one of our tools.
type toolCall struct {
	ID       string `json:"id"`
	Type     string `json:"type"`
	Function struct {
		Name      string `json:"name"`
		Arguments string `json:"arguments"`
	} `json:"function"`
}

type chatRequest struct {
	Model      string        `json:"model"`
	Messages   []chatMessage `json:"messages"`
	Tools      []toolSpec    `json:"tools,omitempty"`
	ToolChoice string        `json:"tool_choice,omitempty"`
	// The answer's length limit goes out under ONE of these two names (see
	// chatClient.complete): newer models, such as the GPT-6.2 family, only
	// accept max_completion_tokens, while many other servers only know
	// max_tokens.
	MaxTokens           int `json:"max_tokens,omitempty"`
	MaxCompletionTokens int `json:"max_completion_tokens,omitempty"`
	// MaxAnswerTokens is how long the answer may be; complete() copies it into
	// whichever of the two fields above the server accepts.
	MaxAnswerTokens int `json:"-"`
	// PromptCacheKey groups requests that share a prefix, so the provider
	// sends them to the same prompt cache. Omitted when empty.
	PromptCacheKey string `json:"prompt_cache_key,omitempty"`
	// ReasoningEffort asks a reasoning model to think less or more ("low",
	// "medium", "high"). Omitted when empty.
	ReasoningEffort string `json:"reasoning_effort,omitempty"`
}

type chatResponse struct {
	Choices []struct {
		Message chatMessage `json:"message"`
	} `json:"choices"`
	Usage struct {
		PromptTokens        int `json:"prompt_tokens"`
		CompletionTokens    int `json:"completion_tokens"`
		PromptTokensDetails struct {
			CachedTokens int `json:"cached_tokens"`
		} `json:"prompt_tokens_details"`
	} `json:"usage"`
	Error *struct {
		Message string `json:"message"`
	} `json:"error"`
}

// chatReply is what a successful request returns.
type chatReply struct {
	Message chatMessage
	Usage   Usage
}

// apiError is a request the server answered with a failure.
type apiError struct {
	Status      int
	RateLimited bool
	RetryAfter  time.Duration
	Message     string
}

func (e *apiError) Error() string { return fmt.Sprintf("the API answered %d: %s", e.Status, e.Message) }

// The two names servers use for the answer-length limit.
const (
	paramMaxCompletionTokens = "max_completion_tokens"
	paramMaxTokens           = "max_tokens"
)

// learnedParams remembers, per server address, which of the two names worked,
// so only the first request to a server that wants the other one is repeated.
var learnedParams sync.Map // completions URL -> parameter name

// chatClient talks to one OpenAI-compatible server.
type chatClient struct {
	http     *http.Client
	endpoint string
	key      string
}

// checkEndpoint accepts only a plain http(s) address without embedded
// credentials: the key must travel in a header, never in the address.
func checkEndpoint(raw string) error {
	u, err := url.Parse(raw)
	switch {
	case err != nil:
		return fmt.Errorf("the API address is not valid: %w", err)
	case u.Scheme != "http" && u.Scheme != "https":
		return fmt.Errorf("the API address must start with http:// or https://, got %q", raw)
	case u.Host == "":
		return fmt.Errorf("the API address %q has no host", raw)
	case u.User != nil:
		return errors.New("the API address must not contain a user name or password")
	}
	return nil
}

// isLoopbackEndpoint reports whether raw points at localhost, 127.0.0.1, or ::1.
func isLoopbackEndpoint(raw string) bool {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return false
	}
	host := u.Hostname()
	if strings.EqualFold(host, "localhost") {
		return true
	}
	addr, err := netip.ParseAddr(host)
	return err == nil && addr.IsLoopback()
}

// completionsURL is the address requests are posted to.
func (c *chatClient) completionsURL() string {
	base := strings.TrimRight(c.endpoint, "/")
	if strings.HasSuffix(base, "/chat/completions") {
		return base
	}
	return base + "/chat/completions"
}

// tokenParam is the name to try first: what worked before for this server, or
// max_completion_tokens, which current OpenAI models require.
func (c *chatClient) tokenParam() string {
	if name, ok := learnedParams.Load(c.completionsURL()); ok {
		return name.(string)
	}
	return paramMaxCompletionTokens
}

func otherParam(name string) string {
	if name == paramMaxTokens {
		return paramMaxCompletionTokens
	}
	return paramMaxTokens
}

// rejectsParam says whether a failed answer is the server refusing the
// answer-length parameter we used, as opposed to any other problem.
func rejectsParam(err error, name string) bool {
	var apiErr *apiError
	if !errors.As(err, &apiErr) || (apiErr.Status != http.StatusBadRequest && apiErr.Status != http.StatusUnprocessableEntity) {
		return false
	}
	message := strings.ToLower(apiErr.Message)
	if !strings.Contains(message, name) {
		return false
	}
	for _, sign := range []string{"unsupported", "unrecognized", "unknown", "not supported", "not permitted", "unexpected", "extra", "instead"} {
		if strings.Contains(message, sign) {
			return true
		}
	}
	return false
}

// complete sends one request. The answer-length limit goes out as
// max_completion_tokens; if the server refuses that name it is sent once more
// as max_tokens (or the other way round), and the name that worked is
// remembered. A refused request is not billed, so the repeat costs nothing.
//
// A server that answered with a failure is reported as *apiError; anything
// else (no network, cancelled) is a plain error.
func (c *chatClient) complete(ctx context.Context, body chatRequest) (chatReply, error) {
	name := c.tokenParam()
	reply, err := c.send(ctx, body, name)
	if err == nil || !rejectsParam(err, name) {
		return reply, err
	}
	other := otherParam(name)
	reply, retryErr := c.send(ctx, body, other)
	if retryErr != nil {
		return chatReply{}, retryErr
	}
	learnedParams.Store(c.completionsURL(), other)
	return reply, nil
}

// send makes one attempt, with the answer limit under the given name.
func (c *chatClient) send(ctx context.Context, body chatRequest, param string) (chatReply, error) {
	body.MaxTokens, body.MaxCompletionTokens = 0, 0
	if param == paramMaxTokens {
		body.MaxTokens = body.MaxAnswerTokens
	} else {
		body.MaxCompletionTokens = body.MaxAnswerTokens
	}
	payload, err := json.Marshal(body)
	if err != nil {
		return chatReply{}, fmt.Errorf("encode request: %w", err)
	}
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, c.completionsURL(), bytes.NewReader(payload))
	if err != nil {
		return chatReply{}, c.scrub(err)
	}
	if c.key != "" {
		httpReq.Header.Set("Authorization", "Bearer "+c.key)
	}
	httpReq.Header.Set("Content-Type", "application/json")

	resp, err := c.http.Do(httpReq)
	if err != nil {
		if ctx.Err() != nil {
			return chatReply{}, ctx.Err()
		}
		return chatReply{}, c.scrub(err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes))
	if err != nil {
		return chatReply{}, c.scrub(err)
	}

	var parsed chatResponse
	jsonErr := json.Unmarshal(raw, &parsed)

	if resp.StatusCode != http.StatusOK {
		return chatReply{}, &apiError{
			Status:      resp.StatusCode,
			RateLimited: resp.StatusCode == http.StatusTooManyRequests,
			RetryAfter:  parseRetryAfterHeader(resp.Header.Get("Retry-After"), time.Now()),
			Message:     c.failureText(parsed, raw),
		}
	}
	if jsonErr != nil || len(parsed.Choices) == 0 {
		return chatReply{}, fmt.Errorf("the API sent an answer that could not be understood: %s", c.failureText(parsed, raw))
	}
	return chatReply{
		Message: parsed.Choices[0].Message,
		Usage: Usage{
			PromptTokens:     parsed.Usage.PromptTokens,
			CompletionTokens: parsed.Usage.CompletionTokens,
			CachedTokens:     min(parsed.Usage.PromptTokensDetails.CachedTokens, parsed.Usage.PromptTokens),
		},
	}, nil
}

// failureText picks the most helpful short explanation out of a failed answer.
func (c *chatClient) failureText(parsed chatResponse, raw []byte) string {
	msg := strings.TrimSpace(string(raw))
	if parsed.Error != nil && parsed.Error.Message != "" {
		msg = parsed.Error.Message
	}
	if len(msg) > 300 {
		msg = msg[:300] + "..."
	}
	return c.redact(msg)
}

// scrub removes the key from an error before it can reach a log or a ticket.
func (c *chatClient) scrub(err error) error { return errors.New(c.redact(err.Error())) }

func (c *chatClient) redact(s string) string {
	if c.key == "" {
		return s
	}
	return strings.ReplaceAll(s, c.key, "[key hidden]")
}

// parseRetryAfterHeader understands both forms of the header: a number of
// seconds, or a date.
func parseRetryAfterHeader(value string, now time.Time) time.Duration {
	value = strings.TrimSpace(value)
	if seconds, err := strconv.Atoi(value); err == nil && seconds > 0 {
		return time.Duration(seconds) * time.Second
	}
	if at, err := http.ParseTime(value); err == nil && at.After(now) {
		return at.Sub(now)
	}
	return 0
}
