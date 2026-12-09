package tui

import (
	"strings"
	"unicode"

	"github.com/charmbracelet/lipgloss"
)

// A unified diff, cut into the lines the timeline draws. The change is shown
// in place: added lines in accent, removed lines in alert, and the code
// inside them coloured just enough to be read at a glance. The accent is the
// only decoration, because the brand kit keeps accent, muted and alert for
// state.

// diffResult is one commit's change as the timeline needs it: the text, why
// it could not be read, and whether the read has finished.
type diffResult struct {
	text   string
	err    error
	loaded bool
}

// diffLine is one line of a change.
type diffLine struct {
	// kind is 'h' for a file header, '@' for a hunk, '+' added, '-' removed
	// and ' ' for context.
	kind byte
	text string
	// path is the file a header line names.
	path string
}

// parseDiff reads unified diff text into the lines worth showing: file
// headers, hunks and the changed lines. Context lines are kept so a change
// reads in place rather than as two disconnected lists.
func parseDiff(text string) []diffLine {
	var out []diffLine
	for _, raw := range strings.Split(text, "\n") {
		switch {
		case strings.HasPrefix(raw, "diff --git "):
			out = append(out, diffLine{kind: 'h', path: diffPath(raw)})
		case strings.HasPrefix(raw, "+++ "), strings.HasPrefix(raw, "--- "):
			continue // the file header above already names the file
		case strings.HasPrefix(raw, "@@"):
			out = append(out, diffLine{kind: '@', text: raw})
		case strings.HasPrefix(raw, "+"):
			out = append(out, diffLine{kind: '+', text: raw[1:]})
		case strings.HasPrefix(raw, "-"):
			out = append(out, diffLine{kind: '-', text: raw[1:]})
		case strings.HasPrefix(raw, " "):
			out = append(out, diffLine{kind: ' ', text: raw[1:]})
		}
	}
	return out
}

// diffPath is the file a "diff --git a/x b/y" header names.
func diffPath(header string) string {
	fields := strings.Fields(header)
	if len(fields) < 4 {
		return ""
	}
	return strings.TrimPrefix(fields[3], "b/")
}

// diffFiles is how many files a parsed change touches.
func diffFiles(lines []diffLine) int {
	n := 0
	for _, d := range lines {
		if d.kind == 'h' {
			n++
		}
	}
	return n
}

// diffLineText draws one line of a change in the room it has.
func diffLineText(d diffLine, room int) string {
	switch d.kind {
	case 'h':
		return mutedStyle.Render(clip("▸ "+d.path, room))
	case '@':
		return accentStyle.Render(clip(d.text, room))
	case '+':
		return accentStyle.Render("+") + highlightCode(clip(d.text, room-1), accentStyle)
	case '-':
		return alertStyle.Render("-") + highlightCode(clip(d.text, room-1), alertStyle)
	}
	return dimStyle.Render(clip(" "+d.text, room))
}

// codeKeywords are the words worth picking out of a changed line. The list is
// deliberately small: it covers the languages Atrui writes, and a word that is
// missing simply stays in the line's own colour.
var codeKeywords = map[string]bool{
	"func": true, "return": true, "if": true, "else": true, "for": true,
	"range": true, "var": true, "const": true, "type": true, "struct": true,
	"interface": true, "package": true, "import": true, "go": true, "defer": true,
	"switch": true, "case": true, "default": true, "break": true, "continue": true,
	"map": true, "chan": true, "select": true, "nil": true, "true": true, "false": true,
	"class": true, "function": true, "let": true, "new": true, "this": true,
	"export": true, "from": true, "async": true, "await": true, "try": true,
	"catch": true, "throw": true, "def": true, "elif": true, "None": true,
	"True": true, "False": true, "and": true, "or": true, "not": true, "in": true,
}

// highlightCode colours the parts of one line of code: comments in dim,
// strings brighter than the line, and keywords and numbers in accent. It is
// deliberately small — enough to make a diff scannable, not a parser.
func highlightCode(line string, base lipgloss.Style) string {
	var b strings.Builder
	r := []rune(line)
	for i := 0; i < len(r); {
		switch {
		case isCommentStart(r, i):
			b.WriteString(dimStyle.Render(string(r[i:])))
			return b.String()
		case r[i] == '"' || r[i] == '\'' || r[i] == '`':
			j := stringEnd(r, i)
			b.WriteString(inkStyle.Render(string(r[i:j])))
			i = j
		case unicode.IsLetter(r[i]) || r[i] == '_':
			j := i
			for j < len(r) && (unicode.IsLetter(r[j]) || unicode.IsDigit(r[j]) || r[j] == '_') {
				j++
			}
			word := string(r[i:j])
			if codeKeywords[word] {
				b.WriteString(accentStyle.Render(word))
			} else {
				b.WriteString(base.Render(word))
			}
			i = j
		case unicode.IsDigit(r[i]):
			j := i
			for j < len(r) && (unicode.IsDigit(r[j]) || r[j] == '.') {
				j++
			}
			b.WriteString(accentStyle.Render(string(r[i:j])))
			i = j
		default:
			// Everything else is plain, so it is written in one run rather
			// than a style call per character.
			j := i
			for j < len(r) && !isCodeStart(r, j) {
				j++
			}
			if j == i {
				j++
			}
			b.WriteString(base.Render(string(r[i:j])))
			i = j
		}
	}
	return b.String()
}

// isCodeStart says whether a character begins something worth colouring.
func isCodeStart(r []rune, i int) bool {
	switch {
	case r[i] == '"' || r[i] == '\'' || r[i] == '`':
		return true
	case unicode.IsLetter(r[i]) || r[i] == '_' || unicode.IsDigit(r[i]):
		return true
	}
	return isCommentStart(r, i)
}

// isCommentStart says whether a comment begins here: // anywhere, or a # at
// the start of a word, which is how Python and shell write one.
func isCommentStart(r []rune, i int) bool {
	if i+1 < len(r) && r[i] == '/' && r[i+1] == '/' {
		return true
	}
	return r[i] == '#' && (i == 0 || unicode.IsSpace(r[i-1]))
}

// stringEnd is the index just past the string that opens at i.
func stringEnd(r []rune, i int) int {
	quote := r[i]
	for j := i + 1; j < len(r); j++ {
		if r[j] == '\\' {
			j++
			continue
		}
		if r[j] == quote {
			return j + 1
		}
	}
	return len(r)
}
