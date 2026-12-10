package harness

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"
)

// dispatcher routes each request to the adapter registered for its agent.
type dispatcher struct {
	adapters map[Agent]Adapter
}

// New returns a Harness with every built-in adapter: Codex, Claude and Vibe,
// which run the `codex`, `claude` and `vibe` programs found on PATH, the gateway, which talks
// to OpenAI-compatible HTTP APIs, Anthropic, which talks to the Messages API,
// Bedrock, which talks to Amazon Bedrock's Converse API, and AgentRun, which
// hands the whole run to AgentRun Cloud.
func New() Harness {
	return NewWith(codexAdapter{bin: "codex"}, claudeAdapter{bin: "claude"}, vibeAdapter{bin: "vibe"}, newGatewayAdapter(), newAnthropicAdapter(), newBedrockAdapter(), newAgentRunAdapter())
}

// NewWith returns a Harness that only knows the given adapters. It is how
// tests and future agents plug in.
func NewWith(adapters ...Adapter) Harness {
	d := &dispatcher{adapters: make(map[Agent]Adapter, len(adapters))}
	for _, a := range adapters {
		d.adapters[a.Agent()] = a
	}
	return d
}

func (d *dispatcher) ExecuteTicket(ctx context.Context, req Request) (Result, error) {
	if err := validateRequest(req); err != nil {
		return Result{}, fmt.Errorf("%w: %v", ErrInvalidRequest, err)
	}
	adapter, ok := d.adapters[req.Agent]
	if !ok {
		return Result{}, fmt.Errorf("%w: %q", ErrUnknownAgent, req.Agent)
	}
	if req.Timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, req.Timeout)
		defer cancel()
	}
	return adapter.Execute(ctx, req)
}

func (d *dispatcher) Agents() []Agent {
	return slices.Sorted(maps.Keys(d.adapters))
}

// validateRequest checks the fields each kind of agent relies on. Command-line
// agents need a seat home, because running without it would fall back to
// whatever login the machine happens to have, defeating seat isolation. The
// gateway and AgentRun have no seat; they need an address, a key, a model and
// a meter instead.
func validateRequest(req Request) error {
	required := map[string]string{
		"ticket id": req.TicketID,
		"prompt":    req.Prompt,
		"work dir":  req.WorkDir,
	}
	if req.Agent == AgentGateway || req.Agent == AgentBedrock || req.Agent == AgentAnthropic {
		required["api endpoint"], required["model"] = req.Endpoint, req.Model
		if req.Agent != AgentGateway || !isLoopbackEndpoint(req.Endpoint) {
			required["api key"] = req.APIKey
		}
		if req.Meter == nil {
			return errors.New("a meter is required, so that spending is always counted")
		}
		if err := checkEndpoint(req.Endpoint); err != nil {
			return err
		}
		if req.Agent == AgentBedrock && req.SecretKey == "" && req.SessionToken != "" {
			return errors.New("a session token needs a secret key as well")
		}
	} else if req.Agent == AgentAgentRun {
		required["api endpoint"], required["api key"], required["model"] = req.Endpoint, req.APIKey, req.Model
		if req.RunMeter == nil {
			return errors.New("a run meter is required, so that spending is always counted")
		}
		if _, err := normalizeAgentRunBase(req.Endpoint); err != nil {
			return err
		}
	} else {
		required["seat home"] = req.SeatHome
	}
	for _, name := range slices.Sorted(maps.Keys(required)) {
		if strings.TrimSpace(required[name]) == "" {
			return fmt.Errorf("%s is required", name)
		}
	}
	for name, value := range map[string]string{"model": req.Model, "reasoning": req.Reasoning} {
		if !safeFlagValue.MatchString(value) {
			return fmt.Errorf("%s %q contains characters that are not allowed", name, value)
		}
	}
	return nil
}

// safeFlagValue allows empty values and plain names such as "gpt-5-codex" or
// "high". Anything else could smuggle extra options into the command line.
var safeFlagValue = regexp.MustCompile(`^[A-Za-z0-9._:/-]*$`)

// Ask hands the question to the adapter for q.Agent, if that adapter can
// answer single questions.
func (d *dispatcher) Ask(ctx context.Context, q Question) (Answer, error) {
	adapter, ok := d.adapters[q.Agent]
	if !ok {
		return Answer{}, fmt.Errorf("%w: %q", ErrUnknownAgent, q.Agent)
	}
	asker, ok := adapter.(Asker)
	if !ok {
		return Answer{}, fmt.Errorf("%w: %q", ErrCannotAsk, q.Agent)
	}
	if strings.TrimSpace(q.Text) == "" {
		return Answer{}, fmt.Errorf("%w: the question is empty", ErrInvalidRequest)
	}
	return asker.Ask(ctx, q)
}
