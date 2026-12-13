package main

import (
	"fmt"
	"regexp"
	"strings"
	"unicode"

	"github.com/koryei/atrui/internal/blackboard"
)

// buildPrompt turns a ticket into the instructions an agent receives.
//
// The agent works alone in its own copy of the project and cannot ask questions,
// so the prompt states the boundaries plainly: which files it may change, how
// its work is judged, and that Atrui (not the agent) takes care of git.
func buildPrompt(t blackboard.Ticket) string {
	var b strings.Builder
	fmt.Fprintf(&b, "You are working on ticket %s: %s\n", t.ID, t.Title)
	if strings.TrimSpace(t.Description) != "" {
		fmt.Fprintf(&b, "\n%s\n", strings.TrimSpace(t.Description))
	}
	fmt.Fprintf(&b, "\nRules:\n")
	fmt.Fprintf(&b, "- You may create or change files ONLY inside: %s\n", strings.Join(t.FileScope, ", "))
	fmt.Fprintf(&b, "  Changes anywhere else make the whole ticket fail, so do not touch other files.\n")
	if t.AcceptanceCmd != "" {
		fmt.Fprintf(&b, "- Your work is accepted only if this command exits successfully: %s\n", t.AcceptanceCmd)
		fmt.Fprintf(&b, "  Run it yourself before you finish and fix anything it reports.\n")
	}
	fmt.Fprintf(&b, "- Do not run git commit, git push or git merge. Atrui commits and merges for you.\n")
	fmt.Fprintf(&b, "- Never write passwords, tokens or other secrets into any file.\n")
	fmt.Fprintf(&b, "- Keep the change small and focused on this ticket only.\n")
	if t.Note != "" && t.Attempts > 1 {
		fmt.Fprintf(&b, "\nA previous attempt did not succeed. What went wrong:\n%s\n", t.Note)
	}
	return b.String()
}

// maxSubjectLength is the longest commit subject allowed by the project's
// commit rules.
const maxSubjectLength = 72

// commitMessage builds a Conventional Commits subject for a finished ticket,
// for example "feat(pool): persist the usage window". The scope comes from the
// ticket's first file scope and the subject from its title, lower-cased at the
// start, without a trailing period, and at most 72 characters long.
func commitMessage(t blackboard.Ticket) string {
	scope := commitScope(t.FileScope)
	if len(scope) > 32 {
		scope = strings.TrimRight(scope[:32], "-_.")
		if scope == "" {
			scope = "pkg"
		}
	}
	prefix := fmt.Sprintf("%s(%s): ", commitType(t), scope)
	subject := strings.TrimRight(strings.TrimSpace(t.Title), ". ")
	if r := []rune(subject); len(r) > 0 {
		r[0] = unicode.ToLower(r[0])
		subject = string(r)
	}
	if room := maxSubjectLength - len(prefix); len(subject) > room {
		if room <= 3 {
			subject = shorten(subject, max(room, 0))
		} else {
			// shorten cuts on a character boundary, so accents are never split.
			subject = strings.TrimSpace(strings.TrimSuffix(shorten(subject, room-3), "...")) + "..."
		}
	}
	return prefix + subject
}

// commitType picks the Conventional Commits type from the first word of the
// ticket's title, falling back to the ticket's role: QA tickets are tests and
// everything else is a feature.
func commitType(t blackboard.Ticket) string {
	words := strings.FieldsFunc(strings.ToLower(t.Title), func(r rune) bool { return !unicode.IsLetter(r) })
	first := ""
	if len(words) > 0 {
		first = words[0]
	}
	switch first {
	case "fix", "repair", "resolve", "correct":
		return "fix"
	case "refactor", "simplify", "restructure", "split", "extract":
		return "refactor"
	case "document", "docs", "explain":
		return "docs"
	case "optimize", "speed":
		return "perf"
	case "test", "cover":
		return "test"
	}
	if t.Role == "qa" {
		return "test"
	}
	return "feat"
}

var nonScopeChars = regexp.MustCompile(`[^a-z0-9]+`)

// commitScope names the part of the project a ticket touches: the last folder
// or file name of its first file scope ("internal/pool/" becomes "pool").
func commitScope(scope []string) string {
	if len(scope) == 0 {
		return "project"
	}
	parts := strings.FieldsFunc(scope[0], func(r rune) bool { return r == '/' || r == '\\' })
	if len(parts) == 0 {
		return "project"
	}
	name := strings.ToLower(parts[len(parts)-1])
	if dot := strings.LastIndex(name, "."); dot > 0 {
		name = name[:dot]
	}
	name = strings.Trim(nonScopeChars.ReplaceAllString(name, "-"), "-")
	if name == "" {
		return "project"
	}
	return name
}
