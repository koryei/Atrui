package harness

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/koryei/atrui/internal/aws"
)

// This file is Bedrock's phone line. Amazon Bedrock speaks its own protocol,
// the Converse API, rather than OpenAI's: the conversation is a list of content
// blocks, tools are declared in a Bedrock shape, and the whole request is
// signed with an AWS credential. The translation to and from the shapes the
// agent loop already uses lives here, so the loop itself is shared with the
// gateway (impl_gateway.go) unchanged.

// bedrockAdapter runs the built-in agent loop against Amazon Bedrock.
type bedrockAdapter struct {
	client *http.Client
}

func newBedrockAdapter() bedrockAdapter {
	return bedrockAdapter{client: &http.Client{Timeout: 3 * time.Minute}}
}

func (bedrockAdapter) Agent() Agent { return AgentBedrock }

func (b bedrockAdapter) Execute(ctx context.Context, req Request) (Result, error) {
	started := time.Now()
	run, err := newBedrockRun(b.client, req)
	if err != nil {
		return Result{}, fmt.Errorf("%w: %v", ErrInvalidRequest, err)
	}
	res, err := run.loop(ctx)
	res.Duration = time.Since(started)
	return res, err
}

// Ask answers one question over the Converse API, the same way the gateway
// does over the OpenAI protocol.
func (b bedrockAdapter) Ask(ctx context.Context, q Question) (Answer, error) {
	client, err := bedrockClientFor(b.client, q.Endpoint, q.APIKey, q.SecretKey, q.SessionToken)
	if err != nil {
		return Answer{}, fmt.Errorf("%w: %v", ErrInvalidRequest, err)
	}
	return askWith(ctx, q, client)
}

// bedrockClient talks to one Bedrock endpoint.
type bedrockClient struct {
	http     *http.Client
	endpoint string // for example https://bedrock-runtime.us-east-1.amazonaws.com
	cred     aws.Credential
	// region is only needed for signing; it is empty for a bearer API key.
	region string
}

func newBedrockClient(httpClient *http.Client, req Request) (*bedrockClient, error) {
	return bedrockClientFor(httpClient, req.Endpoint, req.APIKey, req.SecretKey, req.SessionToken)
}

func bedrockClientFor(httpClient *http.Client, endpoint, accessKey, secretKey, sessionToken string) (*bedrockClient, error) {
	if err := checkEndpoint(endpoint); err != nil {
		return nil, err
	}
	c := &bedrockClient{
		http:     httpClient,
		endpoint: strings.TrimRight(endpoint, "/"),
		cred:     aws.Credential{AccessKeyID: accessKey, SecretAccessKey: secretKey, SessionToken: sessionToken},
	}
	if secretKey != "" {
		c.region = bedrockRegion(endpoint)
		if c.region == "" {
			return nil, fmt.Errorf("cannot tell the AWS region from %q; use an address like https://bedrock-runtime.us-east-1.amazonaws.com or set AWS_REGION", endpoint)
		}
	}
	return c, nil
}

// bedrockRegion reads the region out of a Bedrock endpoint's host name,
// falling back to the usual AWS environment variables.
func bedrockRegion(endpoint string) string {
	if u, err := url.Parse(endpoint); err == nil {
		host := u.Hostname()
		if rest, ok := strings.CutPrefix(host, "bedrock-runtime."); ok {
			for _, suffix := range []string{".amazonaws.com.cn", ".amazonaws.com"} {
				if region, found := strings.CutSuffix(rest, suffix); found && region != "" {
					return region
				}
			}
		}
	}
	if region := os.Getenv("AWS_REGION"); region != "" {
		return region
	}
	return os.Getenv("AWS_DEFAULT_REGION")
}

func (c *bedrockClient) converseURL(model string) string {
	return c.endpoint + "/model/" + url.PathEscape(model) + "/converse"
}

// complete sends one Converse request and reads the answer back into the
// shapes the agent loop knows.
func (c *bedrockClient) complete(ctx context.Context, body chatRequest) (chatReply, error) {
	payload, err := json.Marshal(converseRequestFor(body))
	if err != nil {
		return chatReply{}, fmt.Errorf("encode request: %w", err)
	}
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, c.converseURL(body.Model), bytes.NewReader(payload))
	if err != nil {
		return chatReply{}, c.scrub(err)
	}
	httpReq.Header.Set("Content-Type", "application/json")
	if c.cred.SecretAccessKey != "" {
		aws.Sign(httpReq, payload, c.region, "bedrock", c.cred, time.Now())
	} else {
		httpReq.Header.Set("Authorization", "Bearer "+c.cred.AccessKeyID)
	}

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

	var parsed converseResponse
	jsonErr := json.Unmarshal(raw, &parsed)
	if resp.StatusCode != http.StatusOK {
		return chatReply{}, &apiError{
			Status:      resp.StatusCode,
			RateLimited: resp.StatusCode == http.StatusTooManyRequests,
			RetryAfter:  parseRetryAfterHeader(resp.Header.Get("Retry-After"), time.Now()),
			Message:     c.redact(bedrockFailureText(parsed.Message, raw)),
		}
	}
	if jsonErr != nil {
		return chatReply{}, fmt.Errorf("Bedrock sent an answer that could not be understood: %s", c.redact(strings.TrimSpace(string(raw))))
	}
	return parsed.reply(), nil
}

// scrub and redact keep the AWS credential out of anything logged.
func (c *bedrockClient) scrub(err error) error { return fmt.Errorf("%s", c.redact(err.Error())) }

func (c *bedrockClient) redact(s string) string {
	for _, secret := range []string{c.cred.SecretAccessKey, c.cred.SessionToken, c.cred.AccessKeyID} {
		if secret != "" {
			s = strings.ReplaceAll(s, secret, "[key hidden]")
		}
	}
	return s
}

func bedrockFailureText(message string, raw []byte) string {
	msg := strings.TrimSpace(message)
	if msg == "" {
		msg = strings.TrimSpace(string(raw))
	}
	if len(msg) > 300 {
		msg = msg[:300] + "..."
	}
	return msg
}

// ---------------------------------------------------------------------------
// The Converse protocol
// ---------------------------------------------------------------------------

type converseRequest struct {
	Messages        []converseMessage   `json:"messages"`
	System          []converseBlock     `json:"system,omitempty"`
	InferenceConfig *converseInference  `json:"inferenceConfig,omitempty"`
	ToolConfig      *converseToolConfig `json:"toolConfig,omitempty"`
}

type converseMessage struct {
	Role    string          `json:"role"`
	Content []converseBlock `json:"content"`
}

// converseBlock is one content block in either direction: text, a tool the
// model wants to call, or the result of one.
type converseBlock struct {
	Text       *string             `json:"text,omitempty"`
	ToolUse    *converseToolUse    `json:"toolUse,omitempty"`
	ToolResult *converseToolResult `json:"toolResult,omitempty"`
}

type converseToolUse struct {
	ToolUseID string          `json:"toolUseId"`
	Name      string          `json:"name"`
	Input     json.RawMessage `json:"input"`
}

type converseToolResult struct {
	ToolUseID string          `json:"toolUseId"`
	Content   []converseBlock `json:"content"`
}

type converseInference struct {
	MaxTokens int `json:"maxTokens"`
}

type converseToolConfig struct {
	Tools      []converseTool     `json:"tools"`
	ToolChoice converseToolChoice `json:"toolChoice"`
}

type converseTool struct {
	ToolSpec converseToolSpec `json:"toolSpec"`
}

type converseToolSpec struct {
	Name        string              `json:"name"`
	Description string              `json:"description,omitempty"`
	InputSchema converseInputSchema `json:"inputSchema"`
}

type converseInputSchema struct {
	JSON map[string]any `json:"json"`
}

type converseToolChoice struct {
	Auto struct{} `json:"auto"`
}

type converseResponse struct {
	Output struct {
		Message converseMessage `json:"message"`
	} `json:"output"`
	StopReason string `json:"stopReason"`
	Usage      struct {
		InputTokens           int `json:"inputTokens"`
		OutputTokens          int `json:"outputTokens"`
		CacheReadInputTokens  int `json:"cacheReadInputTokens"`
		CacheWriteInputTokens int `json:"cacheWriteInputTokens"`
	} `json:"usage"`
	// Message is Bedrock's explanation when the request failed.
	Message string `json:"message"`
}

// reply turns Bedrock's answer into the loop's chatReply.
func (r converseResponse) reply() chatReply {
	var (
		texts     []string
		toolCalls []toolCall
	)
	for _, block := range r.Output.Message.Content {
		switch {
		case block.Text != nil:
			if t := strings.TrimSpace(*block.Text); t != "" {
				texts = append(texts, *block.Text)
			}
		case block.ToolUse != nil:
			args := "{}"
			if len(block.ToolUse.Input) > 0 {
				args = string(block.ToolUse.Input)
			}
			call := toolCall{ID: block.ToolUse.ToolUseID, Type: "function"}
			call.Function.Name = block.ToolUse.Name
			call.Function.Arguments = args
			toolCalls = append(toolCalls, call)
		}
	}
	msg := chatMessage{Role: "assistant", ToolCalls: toolCalls}
	if len(texts) > 0 {
		join := strings.Join(texts, "\n")
		msg.Content = &join
	}
	return chatReply{
		Message: msg,
		Usage: Usage{
			PromptTokens:     r.Usage.InputTokens,
			CompletionTokens: r.Usage.OutputTokens,
			CachedTokens:     min(r.Usage.CacheReadInputTokens, r.Usage.InputTokens),
		},
	}
}

// converseRequestFor translates one chat request into Bedrock's shape.
func converseRequestFor(body chatRequest) converseRequest {
	system, messages, _ := converseMessages(body.Messages)
	out := converseRequest{Messages: messages, System: system, ToolConfig: converseTools(body.Tools)}
	if body.MaxAnswerTokens > 0 {
		out.InferenceConfig = &converseInference{MaxTokens: body.MaxAnswerTokens}
	}
	return out
}

func textBlock(s string) converseBlock { return converseBlock{Text: &s} }

// converseMessages splits the conversation into Bedrock's system blocks and
// messages. Bedrock wants the messages to alternate between user and
// assistant, starting with user, so neighbouring messages of the same role
// (several tool results, say) are merged into one.
func converseMessages(msgs []chatMessage) (system []converseBlock, out []converseMessage, err error) {
	appendBlocks := func(role string, blocks ...converseBlock) {
		if len(blocks) == 0 {
			return
		}
		if n := len(out); n > 0 && out[n-1].Role == role {
			out[n-1].Content = append(out[n-1].Content, blocks...)
			return
		}
		out = append(out, converseMessage{Role: role, Content: blocks})
	}
	for _, m := range msgs {
		switch m.Role {
		case "system":
			if m.Content != nil {
				system = append(system, textBlock(*m.Content))
			}
		case "user":
			var blocks []converseBlock
			if m.Content != nil {
				blocks = append(blocks, textBlock(*m.Content))
			}
			appendBlocks("user", blocks...)
		case "assistant":
			var blocks []converseBlock
			if m.Content != nil && strings.TrimSpace(*m.Content) != "" {
				blocks = append(blocks, textBlock(*m.Content))
			}
			for _, call := range m.ToolCalls {
				blocks = append(blocks, converseBlock{ToolUse: &converseToolUse{
					ToolUseID: call.ID, Name: call.Function.Name, Input: toolInput(call.Function.Arguments),
				}})
			}
			appendBlocks("assistant", blocks...)
		case "tool":
			content := ""
			if m.Content != nil {
				content = *m.Content
			}
			appendBlocks("user", converseBlock{ToolResult: &converseToolResult{
				ToolUseID: m.ToolCallID, Content: []converseBlock{textBlock(content)},
			}})
		}
	}
	return system, out, nil
}

// toolInput turns the model's arguments string into the JSON object Bedrock
// requires. Broken arguments become an empty object; the toolbox then tells
// the model what was wrong with them.
func toolInput(arguments string) json.RawMessage {
	trimmed := strings.TrimSpace(arguments)
	if trimmed != "" && json.Valid([]byte(trimmed)) && strings.HasPrefix(trimmed, "{") {
		return json.RawMessage(trimmed)
	}
	return json.RawMessage("{}")
}

// converseTools declares the toolbox in Bedrock's shape.
func converseTools(specs []toolSpec) *converseToolConfig {
	if len(specs) == 0 {
		return nil
	}
	tools := make([]converseTool, 0, len(specs))
	for _, s := range specs {
		tools = append(tools, converseTool{ToolSpec: converseToolSpec{
			Name: s.Function.Name, Description: s.Function.Description,
			InputSchema: converseInputSchema{JSON: s.Function.Parameters},
		}})
	}
	return &converseToolConfig{Tools: tools, ToolChoice: converseToolChoice{}}
}
