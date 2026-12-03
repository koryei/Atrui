package harness

import "context"

// opencodeAdapter runs tickets with the headless OpenCode CLI (`opencode run`).
//
// Unlike Codex and Claude, OpenCode is not given a per-seat login folder: it
// uses whatever providers and keys the machine's OpenCode is already set up
// with. That is why a request for it does not need a seat home.
type opencodeAdapter struct {
	bin string // the program to run; "opencode" unless a test points it elsewhere
}

func (opencodeAdapter) Agent() Agent { return AgentOpenCode }

func (a opencodeAdapter) Execute(ctx context.Context, req Request) (Result, error) {
	return runAgent(ctx, buildOpenCodeInvocation(a.bin, req), "opencode")
}

// buildOpenCodeInvocation assembles the command line, for example:
//
//	opencode run --auto --model provider/model "<prompt>"
//
// --auto approves the tool permissions that are not explicitly denied, because
// nobody is watching a headless run to click "allow". The worktree is the
// working folder, so the agent only sees that checkout.
func buildOpenCodeInvocation(bin string, req Request) invocation {
	args := []string{"run", "--auto"}
	if req.Model != "" {
		args = append(args, "--model", req.Model)
	}
	args = append(args, req.Prompt) // the prompt is always last
	return invocation{Name: bin, Args: args, Env: agentEnv(req), Dir: req.WorkDir}
}
