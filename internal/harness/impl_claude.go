package harness

import "context"

// claudeAdapter runs tickets with the Claude CLI in headless "print" mode.
//
// Every run gets its own CLAUDE_CONFIG_DIR, the seat's private login folder.
// Claude may edit files without asking (acceptEdits) but is not allowed to run
// shell commands, since nobody is there to approve them. That makes it a good
// fit for planning, writing and reviewing; Codex seats do the command-heavy work.
type claudeAdapter struct {
	bin string // the program to run; "claude" unless a test points it elsewhere
}

func (claudeAdapter) Agent() Agent { return AgentClaude }

func (a claudeAdapter) Execute(ctx context.Context, req Request) (Result, error) {
	if err := requireSeatHome(req, "CLAUDE_CONFIG_DIR="+req.SeatHome+" claude auth login"); err != nil {
		return Result{}, err
	}
	return runAgent(ctx, buildClaudeInvocation(a.bin, req), "claude")
}

// buildClaudeInvocation assembles the command line, for example:
//
//	claude -p "<prompt>" --permission-mode acceptEdits --model <model>
//
// Reasoning effort has no equivalent flag and is ignored.
func buildClaudeInvocation(bin string, req Request) invocation {
	args := []string{"-p", req.Prompt, "--permission-mode", "acceptEdits"}
	if req.Model != "" {
		args = append(args, "--model", req.Model)
	}
	return invocation{
		Name: bin,
		Args: args,
		Env:  agentEnv(req, "CLAUDE_CONFIG_DIR="+req.SeatHome),
		Dir:  req.WorkDir,
	}
}
