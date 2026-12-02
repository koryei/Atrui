package harness

import "context"

// codexAdapter runs tickets with the Codex CLI. Each run gets its own
// CODEX_HOME so every seat keeps a separate login.
//
// Pass 1 stub: it builds the real command but does not start it yet.
type codexAdapter struct{}

func (codexAdapter) Agent() Agent { return AgentCodex }

func (codexAdapter) Execute(ctx context.Context, req Request) (Result, error) {
	if err := ctx.Err(); err != nil {
		return Result{}, err
	}
	return dryRun(buildCodexCommand(req), req), nil
}

func buildCodexCommand(req Request) command {
	return command{
		Name: "codex",
		Args: []string{"exec", req.Prompt},
		Env:  []string{"CODEX_HOME=" + req.SeatHome},
		Dir:  req.WorkDir,
	}
}
