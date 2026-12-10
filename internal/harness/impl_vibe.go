package harness

import (
	"context"
	"fmt"
	"os"
	"strconv"
)

// vibeAdapter runs tickets with Mistral Vibe's headless mode.
//
// Every run gets its own VIBE_HOME, the seat's private login folder, so seats
// never share credentials. Vibe may edit files and run commands in the
// ticket's worktree; --auto-approve means it never stops to ask a person who
// is not there, and --trust trusts the folder for this invocation only.
// The CLI's own dollar cap (--max-price) is set from the run's limit.
type vibeAdapter struct {
	bin string // the program to run; "vibe" unless a test points it elsewhere
}

func (vibeAdapter) Agent() Agent { return AgentVibe }

func (a vibeAdapter) Execute(ctx context.Context, req Request) (Result, error) {
	if err := requireSeatHome(req, "VIBE_HOME="+req.SeatHome+" vibe --setup"); err != nil {
		return Result{}, err
	}
	// The prompt goes through a file: it can be long, and may start with a
	// dash, which the command line would read as an option.
	prompt, err := os.CreateTemp("", "atrui-vibe-prompt-")
	if err != nil {
		return Result{}, fmt.Errorf("write the prompt: %w", err)
	}
	defer os.Remove(prompt.Name())
	if _, err := prompt.WriteString(req.Prompt); err != nil {
		prompt.Close()
		return Result{}, fmt.Errorf("write the prompt: %w", err)
	}
	if err := prompt.Close(); err != nil {
		return Result{}, fmt.Errorf("write the prompt: %w", err)
	}

	return runAgent(ctx, buildVibeInvocation(a.bin, req, prompt.Name()), "vibe")
}

// buildVibeInvocation assembles the command line, for example:
//
//	vibe --prompt-file /tmp/... --output text --trust --auto-approve \
//	  --model mistral-large-latest --max-turns 15 --max-price 1.00
func buildVibeInvocation(bin string, req Request, promptFile string) invocation {
	args := []string{"--prompt-file", promptFile, "--output", "text", "--trust", "--auto-approve"}
	if req.Model != "" {
		args = append(args, "--model", req.Model)
	}
	if req.Reasoning != "" {
		args = append(args, "--thinking", req.Reasoning)
	}
	limits := req.Limits
	if limits.MaxTurns > 0 {
		args = append(args, "--max-turns", strconv.Itoa(limits.MaxTurns))
	}
	if limits.MaxCostUSD > 0 {
		args = append(args, "--max-price", strconv.FormatFloat(limits.MaxCostUSD, 'f', 2, 64))
	}
	if req.Timeout > 0 {
		args = append(args, "--time-limit", strconv.Itoa(int(req.Timeout.Seconds())))
	}
	return invocation{
		Name: bin,
		Args: args,
		Env:  agentEnv(req, "VIBE_HOME="+req.SeatHome),
		Dir:  req.WorkDir,
	}
}
