package harness

import "context"

// claudeAdapter runs tickets with the Claude CLI in headless "print" mode.
// Each run gets its own CLAUDE_CONFIG_DIR so every seat keeps a separate login.
//
// Pass 1 stub: it builds the real command but does not start it yet.
type claudeAdapter struct{}

func (claudeAdapter) Agent() Agent { return AgentClaude }

func (claudeAdapter) Execute(ctx context.Context, req Request) (Result, error) {
	if err := ctx.Err(); err != nil {
		return Result{}, err
	}
	return dryRun(buildClaudeCommand(req), req), nil
}

func buildClaudeCommand(req Request) command {
	return command{
		Name: "claude",
		Args: []string{"-p", req.Prompt},
		Env:  []string{"CLAUDE_CONFIG_DIR=" + req.SeatHome},
		Dir:  req.WorkDir,
	}
}
