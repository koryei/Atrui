package harness

import (
	"fmt"
	"strings"
	"time"
)

// command is a fully prepared process launch: what to run, with which extra
// environment variables, in which folder. Adapters build one from a Request.
type command struct {
	Name string
	Args []string
	Env  []string // extra KEY=VALUE pairs on top of the normal environment
	Dir  string
}

// String renders the command for logs. Long arguments (the prompt) are
// replaced by their length so logs stay readable and prompts stay private.
func (c command) String() string {
	parts := append([]string{}, c.Env...)
	parts = append(parts, c.Name)
	for _, arg := range c.Args {
		if len(arg) > 40 {
			arg = fmt.Sprintf("<%d chars>", len(arg))
		}
		parts = append(parts, arg)
	}
	return strings.Join(parts, " ")
}

// dryRun is the Pass 1 stand-in for really starting the process: it reports
// what would have been launched and claims success.
func dryRun(c command, req Request) Result {
	return Result{
		Success:  true,
		Summary:  fmt.Sprintf("dry run: would start %s for %s", c.Name, req.TicketID),
		Output:   c.String(),
		Duration: time.Duration(0),
	}
}
