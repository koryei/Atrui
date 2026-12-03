package harness

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"
)

// Token bloat is what makes agents expensive: every request re-sends the whole
// conversation. This file keeps each request small. The gateway measures the
// conversation before every request and, when it is too long, replaces the
// oldest tool output with a short note. The model keeps what it just did and
// loses what it did long ago.

// bytesPerToken is deliberately pessimistic. English text averages about four
// bytes per token and code a little less, so assuming three over-counts, and
// over-counting is the safe direction for both the 8k limit and the budget.
const bytesPerToken = 3

const (
	messageOverheadTokens  = 6
	toolCallOverheadTokens = 8
	// The two stubs that replace old content.
	removedOutput = "[earlier output removed to save space]"
	removedArgs   = `{"omitted":"earlier content removed to save space"}`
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

// errContextTooLarge means even after trimming the request cannot fit.
var errContextTooLarge = errors.New("the conversation does not fit in the context limit even after trimming")

// fitContext shrinks old messages, in place, until the conversation is at most
// budget tokens. The first two messages (instructions and the ticket) and
// everything from the model's latest answer onwards are never touched.
func fitContext(msgs []chatMessage, toolsTokens, budget int) error {
	if conversationTokens(msgs, toolsTokens) <= budget {
		return nil
	}
	protectedFrom := len(msgs)
	for i := len(msgs) - 1; i >= 2; i-- {
		if msgs[i].Role == "assistant" {
			protectedFrom = i
			break
		}
	}
	// Oldest first, so recent work survives longest.
	for i := 2; i < protectedFrom; i++ {
		m := &msgs[i]
		switch {
		case m.Role == "tool" && m.Content != nil && len(*m.Content) > len(removedOutput):
			m.Content = text(removedOutput)
		case m.Role == "assistant":
			for j := range m.ToolCalls {
				if len(m.ToolCalls[j].Function.Arguments) > len(removedArgs) {
					m.ToolCalls[j].Function.Arguments = removedArgs
				}
			}
		}
		if conversationTokens(msgs, toolsTokens) <= budget {
			return nil
		}
	}
	return fmt.Errorf("%w (%d tokens, limit %d)", errContextTooLarge, conversationTokens(msgs, toolsTokens), budget)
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

const gatewaySystemPrompt = `You are a careful software engineer working alone in a project folder. Use the tools to look at files and to write your changes. You can only change the files named in the task. Keep changes small and focused. If a check command is available, run it before you finish and fix what it reports. Do not run git. When the work is complete, answer with one short sentence and no tool call.`

// buildGatewayMessages creates the opening conversation: the instructions, then
// the ticket with a summary of SPEC.md. It fails if the ticket alone is too big
// for the limit, because shrinking the ticket itself would change the task.
func buildGatewayMessages(req Request, toolsTokens int, lim Limits) ([]chatMessage, error) {
	budget := lim.MaxContextTokens - lim.MaxCompletionTokens
	user := req.Prompt
	if len(req.FileScope) > 0 {
		user += "\n\nFiles you may change: " + strings.Join(req.FileScope, ", ")
	}
	msgs := []chatMessage{
		{Role: "system", Content: text(gatewaySystemPrompt)},
		{Role: "user", Content: text(user)},
	}

	// Whatever room is left after the ticket, the tools and the working space
	// can hold part of the spec.
	room := budget - conversationTokens(msgs, toolsTokens) - roomForWork
	if room <= 0 {
		return nil, fmt.Errorf("the ticket is too long to send: about %d tokens against a limit of %d per request", conversationTokens(msgs, toolsTokens), budget)
	}
	if spec := specSummary(req.WorkDir, min(maxSpecBytes, room*bytesPerToken)); spec != "" {
		msgs[1].Content = text(user + "\n\nProject spec (summary):\n" + spec)
	}
	return msgs, nil
}
