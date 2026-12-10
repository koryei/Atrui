package harness

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"
)

// Token cost is what makes agents expensive: every request re-sends the whole
// conversation. Providers soften this with a prompt cache: when a request
// starts with exactly the same bytes as an earlier one, that part is served
// from the cache at a fraction of the price. The cache only helps if earlier
// messages never change, so the conversation here is append-only:
//
//   - the opening messages (instructions, then the ticket) are fixed;
//   - every later message is added at the end and never edited again;
//   - tool output is cut to a fixed size at the moment it is added, never later;
//   - a run whose conversation no longer fits stops with a clear reason,
//     instead of quietly rewriting history (which would also break the cache).

// bytesPerToken is deliberately pessimistic. English text averages about four
// bytes per token and code a little less, so assuming three over-counts, and
// over-counting is the safe direction for both the context limit and the budget.
const bytesPerToken = 3

const (
	messageOverheadTokens  = 6
	toolCallOverheadTokens = 8
	// maxToolMessageBytes is the most one tool answer may add to the
	// conversation (about 80,000 tokens). The rest is cut off when it is added.
	maxToolMessageBytes = 250_000
	// roomForWork is how much of the prompt budget is kept free for the tool
	// results the model is about to receive.
	roomForWork = 1500
)

func estimateTokens(s string) int { return (len(s) + bytesPerToken - 1) / bytesPerToken }

func messageTokens(m chatMessage) int {
	n := messageOverheadTokens
	if m.Content != nil {
		n += estimateTokens(*m.Content)
	}
	for _, c := range m.ToolCalls {
		n += estimateTokens(c.Function.Name+c.Function.Arguments) + toolCallOverheadTokens
	}
	return n
}

func conversationTokens(msgs []chatMessage, toolsTokens int) int {
	total := toolsTokens
	for _, m := range msgs {
		total += messageTokens(m)
	}
	return total
}

// errContextFull means the next request would not fit in the context limit.
var errContextFull = errors.New("the conversation has grown past the context limit")

// checkFits reports whether the conversation still fits in budget tokens. It
// never changes the messages: see the note at the top of this file.
func checkFits(msgs []chatMessage, toolsTokens, budget int) error {
	if used := conversationTokens(msgs, toolsTokens); used > budget {
		return fmt.Errorf("%w (about %d tokens, limit %d); the ticket should be split into smaller ones", errContextFull, used, budget)
	}
	return nil
}

// maxSpecBytes is the most of SPEC.md that is ever sent: roughly 1,300 tokens.
const maxSpecBytes = 4000

// specSummary condenses SPEC.md in the worktree: every heading plus the first
// line under it. That keeps the shape of the whole spec at a fraction of its
// size. It returns "" when there is no SPEC.md.
func specSummary(workDir string, maxBytes int) string {
	data, err := os.ReadFile(filepath.Join(workDir, "SPEC.md"))
	if err != nil {
		return ""
	}
	if len(data) > 256*1024 { // a spec this big is not a spec; read only its start
		data = data[:256*1024]
	}

	var out strings.Builder
	add := func(line string) bool {
		if out.Len()+len(line)+1 > maxBytes {
			return false
		}
		out.WriteString(line + "\n")
		return true
	}
	headings, wantFirst := 0, false
	var plain []string
	for _, raw := range strings.Split(string(data), "\n") {
		line := strings.TrimRight(raw, " \t\r")
		switch {
		case strings.HasPrefix(line, "#"):
			headings++
			wantFirst = true
			if !add(cutUTF8(line, 120)) {
				return strings.TrimSpace(out.String())
			}
		case line != "":
			plain = append(plain, cutUTF8(line, 200))
			if wantFirst {
				wantFirst = false
				if !add(cutUTF8(line, 200)) {
					return strings.TrimSpace(out.String())
				}
			}
		}
	}
	if headings == 0 { // no structure to summarise: the opening lines will do
		for _, line := range plain {
			if !add(line) {
				break
			}
		}
	}
	return strings.TrimSpace(out.String())
}

// cutUTF8 shortens s to at most max bytes without splitting a character.
func cutUTF8(s string, max int) string {
	if len(s) <= max {
		return s
	}
	s = s[:max]
	for len(s) > 0 && !utf8.ValidString(s) {
		s = s[:len(s)-1]
	}
	return s + "..."
}

const gatewaySystemPrompt = `You are a careful software engineer working alone in a project folder. Use the tools to look at files and to write your changes. You can only change the files named in the task. Never stop early, never leave placeholders, stubs, TODOs, ellipsis bodies (...), or "not implemented" errors, and implement 100% of every requested endpoint or requirement. Keep changes focused on the ticket. If a check command is available, run it before you finish and fix every failure it reports. Do not run git. When the work is complete and all checks pass, answer with one short sentence and no tool call.`

// buildGatewayMessages creates the opening conversation: the instructions, then
// the ticket with a summary of SPEC.md. It fails if the ticket alone is too big
// for the limit, because shrinking the ticket itself would change the task.
//
// When the request carries a SystemPrefix, that prefix is the instructions. It
// already holds the project's spec and contracts, byte-for-byte the same for
// every run, so no spec summary is added to the ticket.
func buildGatewayMessages(req Request, toolsTokens int, lim Limits) ([]chatMessage, error) {
	budget := lim.MaxContextTokens - lim.MaxCompletionTokens
	user := req.Prompt
	if len(req.FileScope) > 0 {
		user += "\n\nFiles you may change: " + strings.Join(req.FileScope, ", ")
	}
	system := gatewaySystemPrompt
	if req.SystemPrefix != "" {
		system = req.SystemPrefix
	}
	msgs := []chatMessage{
		{Role: "system", Content: text(system)},
		{Role: "user", Content: text(user)},
	}

	// Whatever room is left after the ticket, the tools and the working space
	// can hold part of the spec.
	room := budget - conversationTokens(msgs, toolsTokens) - roomForWork
	if room <= 0 {
		return nil, fmt.Errorf("the ticket is too long to send: about %d tokens against a limit of %d per request", conversationTokens(msgs, toolsTokens), budget)
	}
	if req.SystemPrefix != "" {
		return msgs, nil
	}
	if spec := specSummary(req.WorkDir, min(maxSpecBytes, room*bytesPerToken)); spec != "" {
		msgs[1].Content = text(user + "\n\nProject spec (summary):\n" + spec)
	}
	return msgs, nil
}
