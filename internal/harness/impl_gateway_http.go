package harness

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// This file is the gateway's phone line: it sends one OpenAI-style "chat
// completion" request and reads the answer. It knows nothing about tickets,
// tools or money; those live in the other impl_gateway_*.go files.

// maxResponseBytes stops a misbehaving server from filling memory.
const maxResponseBytes = 4 << 20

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
	MaxTokens  int           `json:"max_tokens"`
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

// completionsURL is the address requests are posted to.
func (c *chatClient) completionsURL() string {
	base := strings.TrimRight(c.endpoint, "/")
	if strings.HasSuffix(base, "/chat/completions") {
		return base
	}
	return base + "/chat/completions"
}

// complete sends one request. A server that answered with a failure is
// reported as *apiError; anything else (no network, cancelled) is a plain error.
func (c *chatClient) complete(ctx context.Context, body chatRequest) (chatReply, error) {
	payload, err := json.Marshal(body)
	if err != nil {
		return chatReply{}, fmt.Errorf("encode request: %w", err)
	}
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, c.completionsURL(), bytes.NewReader(payload))
	if err != nil {
		return chatReply{}, c.scrub(err)
	}
	httpReq.Header.Set("Authorization", "Bearer "+c.key)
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
