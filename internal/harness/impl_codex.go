package harness

import "context"

// codexAdapter runs tickets with the headless Codex CLI (`codex exec`).
//
// Every run gets its own CODEX_HOME, the seat's private login folder, so seats
// never share credentials. Codex may edit files inside the ticket's worktree
// (--sandbox workspace-write) but nowhere else, and it never waits for a human
// to approve anything because nobody is watching.
type codexAdapter struct {
	bin string // the program to run; "codex" unless a test points it elsewhere
}

func (codexAdapter) Agent() Agent { return AgentCodex }

func (a codexAdapter) Execute(ctx context.Context, req Request) (Result, error) {
	if err := requireSeatHome(req, "CODEX_HOME="+req.SeatHome+" codex login"); err != nil {
		return Result{}, err
	}
	return runAgent(ctx, buildCodexInvocation(a.bin, req), "codex")
}

// buildCodexInvocation assembles the command line, for example:
//
//	codex exec --sandbox workspace-write --cd <worktree> --color never \
//	  --model <model> -c model_reasoning_effort="high" "<prompt>"
func buildCodexInvocation(bin string, req Request) invocation {
	args := []string{"exec", "--sandbox", "workspace-write", "--cd", req.WorkDir, "--color", "never"}
	if req.Model != "" {
		args = append(args, "--model", req.Model)
	}
	if req.Reasoning != "" {
		args = append(args, "-c", `model_reasoning_effort="`+req.Reasoning+`"`)
	}
	// The prompt is always last and always after "--": a prompt that begins
	// with a dash is then read as text, never as one more option.
	args = append(args, "--", req.Prompt)

	return invocation{
		Name: bin,
		Args: args,
		Env:  agentEnv(req, "CODEX_HOME="+req.SeatHome),
		Dir:  req.WorkDir,
	}
}
