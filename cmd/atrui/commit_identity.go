package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// commitAuthor returns explicit GIT_AUTHOR_NAME / GIT_AUTHOR_EMAIL overrides
// from the environment when set; empty fields let the blackboard package read
// the repository's git config user.name / user.email.
func (o *orchestrator) commitAuthor() (name, email string) {
	return strings.TrimSpace(os.Getenv("GIT_AUTHOR_NAME")),
		strings.TrimSpace(os.Getenv("GIT_AUTHOR_EMAIL"))
}

// commitCoAuthors builds the Co-authored-by identities for a ticket commit:
// the worker's role/slot identity and the model that generated the work.
func (r *ticketRun) commitCoAuthors() []string {
	var out []string
	project := projectTitle(r.o.repo)
	if worker := workerCoAuthor(project, r.ticket.Role, r.workerID); worker != "" {
		out = append(out, worker)
	}
	accountID := ""
	seatProvider := ""
	if r.lease != nil {
		accountID = r.lease.Account.ID
	} else {
		seatProvider = string(r.seat.Provider)
	}
	if model := modelCoAuthor(r.model, r.endpoint, accountID, seatProvider); model != "" {
		out = append(out, model)
	}
	return out
}

func projectTitle(repo string) string {
	base := strings.TrimSpace(filepath.Base(strings.TrimRight(repo, "/\\")))
	if base == "" || base == "." || base == "/" || base == "\\" {
		return "Atrui"
	}
	return base
}

// workerCoAuthor formats the worker identity using the project, role, and
// 2-digit worker slot ID, e.g. "Orchid Builder 01 <builder-01@atrui.tech>".
func workerCoAuthor(project, role string, workerID int) string {
	if workerID <= 0 {
		workerID = 1
	}
	label, slug := roleIdentity(role)
	return fmt.Sprintf("%s %s %02d <%s-%02d@atrui.tech>", project, label, workerID, slug, workerID)
}

func roleIdentity(role string) (label, slug string) {
	switch strings.ToLower(strings.TrimSpace(role)) {
	case "", "dev", "reserve":
		return "Builder", "builder"
	case "qa":
		return "QA", "qa"
	case "design":
		return "Designer", "designer"
	case "orchestrator":
		return "Orchestrator", "orchestrator"
	default:
		s := emailSlug(role)
		if s == "" {
			return "Builder", "builder"
		}
		return strings.ToUpper(s[:1]) + s[1:], s
	}
}

// modelCoAuthor formats the model identity as a Git Co-authored-by entry.
func modelCoAuthor(model, endpoint, accountID, seatProvider string) string {
	m := strings.TrimSpace(model)
	lowerM := strings.ToLower(m)
	lowerEP := strings.ToLower(strings.TrimSpace(endpoint))
	lowerAcc := strings.ToLower(strings.TrimSpace(accountID))

	if strings.Contains(lowerM, "savant-1.4") || strings.Contains(lowerM, "savant-1-4") {
		return "SubQ Savant 1.4 <savant-1.4@subq.ai>"
	}
	isSubQ := strings.Contains(lowerM, "subq") || strings.Contains(lowerEP, "subq") || strings.HasPrefix(lowerAcc, "subq")
	if isSubQ {
		rest := strings.TrimPrefix(lowerM, "subq-")
		rest = strings.TrimPrefix(rest, "subq/")
		if rest == "" {
			return "SubQ Savant 1.4 <savant-1.4@subq.ai>"
		}
		slug := emailSlug(rest)
		if slug == "" {
			slug = "model"
		}
		return fmt.Sprintf("SubQ %s <%s@subq.ai>", humanizeModel(rest), slug)
	}
	if m != "" {
		slug := emailSlug(m)
		if slug == "" {
			slug = "agent"
		}
		return fmt.Sprintf("%s <%s@atrui.tech>", m, slug)
	}
	if p := strings.TrimSpace(seatProvider); p != "" {
		slug := emailSlug(p)
		if slug == "" {
			slug = "agent"
		}
		return fmt.Sprintf("%s <%s@atrui.tech>", strings.ToUpper(p[:1])+p[1:], slug)
	}
	return ""
}

func humanizeModel(s string) string {
	parts := strings.FieldsFunc(s, func(r rune) bool { return r == '-' || r == '_' || r == '/' })
	for i, p := range parts {
		if len(p) > 0 && p[0] >= 'a' && p[0] <= 'z' {
			parts[i] = strings.ToUpper(p[:1]) + p[1:]
		}
	}
	return strings.Join(parts, " ")
}

func emailSlug(s string) string {
	var b strings.Builder
	lastDash := false
	for _, r := range strings.ToLower(s) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '.' {
			b.WriteRune(r)
			lastDash = false
		} else if !lastDash && b.Len() > 0 {
			b.WriteByte('-')
			lastDash = true
		}
	}
	return strings.Trim(b.String(), "-.")
}
