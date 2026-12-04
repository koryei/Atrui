package main

import (
	"context"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/koryei/atrui/internal/blackboard"
	"github.com/koryei/atrui/internal/bus"
)

// previewTimeout bounds how long a project's preview command may take.
const previewTimeout = 5 * time.Minute

// checkGoal runs after a ticket was merged. When it was the last unfinished
// task of its goal, the goal is marked completed (once), the feed is told, and
// a preview is started if the project has one.
func (o *orchestrator) checkGoal(t blackboard.Ticket) {
	if t.Thread == "" || t.Thread == boardThreadID {
		return
	}
	for _, other := range o.ticketList() {
		if other.Thread == t.Thread && other.Status != blackboard.StatusDone {
			return
		}
	}
	first := false
	rec, err := newGoalLog(o.repo).update(t.Thread, func(r *goalRecord) {
		if r.Completed.IsZero() {
			r.Completed, first = time.Now(), true
		}
	})
	if err != nil || !first {
		return // an unknown goal (written by hand), or another worker already did this
	}
	o.publish(bus.EventGoalCompleted, "", rec.Title, map[string]any{"thread": rec.ID, "tasks": rec.Tasks})
	if o.cfg.PreviewCmd != "" || o.cfg.PreviewURL != "" {
		go o.makePreview(rec)
	}
}

// goalCommits lists the commits a goal's tasks made, newest first, one per
// task. They come from the event log, which records each merge.
func (o *orchestrator) goalCommits(thread string) []string {
	if o.cfg.Bus == nil {
		return nil
	}
	mine := map[string]bool{}
	for _, t := range o.ticketList() {
		if t.Thread == thread {
			mine[t.ID] = true
		}
	}
	events, err := o.cfg.Bus.Query(bus.Filter{Types: []string{bus.EventTicketMerged}, Project: o.cfg.Project, Limit: 2000})
	if err != nil {
		return nil
	}
	seen := map[string]bool{}
	var shas []string
	for _, ev := range events { // newest first, so a task's newest commit wins
		if sha := dataString(ev, "sha"); mine[ev.Ticket] && !seen[ev.Ticket] && sha != "" {
			seen[ev.Ticket] = true
			shas = append(shas, sha)
		}
	}
	return shas
}

// makePreview finds the address where a finished goal can be tried: a fixed
// address from the project's settings, or whatever the preview command prints.
// A failure is remembered as a sentence, never raised: the work is finished
// either way.
func (o *orchestrator) makePreview(rec goalRecord) {
	commits := o.goalCommits(rec.ID)
	tip := ""
	if len(commits) > 0 {
		tip = commits[0]
	}
	link, problem := o.previewFor(rec, tip)
	if _, err := newGoalLog(o.repo).update(rec.ID, func(r *goalRecord) { r.Preview, r.PreviewError = link, problem }); err != nil {
		o.logf("could not save the preview of goal %s: %v", rec.ID, err)
	}
	if problem != "" {
		o.logf("preview of goal %s: %s", rec.ID, problem)
	}
}

func (o *orchestrator) previewFor(rec goalRecord, tip string) (link, problem string) {
	if o.cfg.PreviewCmd == "" {
		replacer := strings.NewReplacer("{goal}", rec.ID, "{commit}", shortSHA(tip))
		link = replacer.Replace(o.cfg.PreviewURL)
		if !isWebAddress(link) {
			return "", "preview_url is not a web address"
		}
		return link, ""
	}
	ctx, cancel := context.WithTimeout(context.Background(), previewTimeout)
	defer cancel()
	if tip == "" {
		return "", "no finished work to preview"
	}
	// The command runs in its own copy of the finished code, so it never
	// disturbs the project folder or the agents working in it.
	folder, err := os.MkdirTemp("", "atrui-preview-")
	if err != nil {
		return "", "could not make a folder for the preview"
	}
	defer os.RemoveAll(folder)
	checkout := filepath.Join(folder, "code")
	if _, err := o.run(ctx, "git", "worktree", "add", "--detach", "-q", checkout, tip); err != nil {
		return "", "could not check out the finished work: " + firstLine(err.Error())
	}
	defer o.run(context.WithoutCancel(ctx), "git", "worktree", "remove", "--force", checkout)

	cmd := exec.CommandContext(ctx, shellName(), shellArgs(o.cfg.PreviewCmd)...)
	cmd.Dir = checkout
	cmd.Env = append(os.Environ(), "ATRUI_GOAL="+rec.ID, "ATRUI_COMMIT="+tip, "ATRUI_PROJECT="+o.cfg.Project)
	out, err := cmd.CombinedOutput()
	if err != nil {
		return "", "the preview command failed: " + firstLine(tailOf(string(out), 300))
	}
	if link = lastWebAddress(string(out)); link == "" {
		return "", "the preview command printed no web address"
	}
	return link, ""
}

var webAddress = regexp.MustCompile(`https?://[^\s"'<>)\]]+`)

// lastWebAddress is the last web address in a command's output, which is
// where deploy tools print the link to what they just published.
func lastWebAddress(output string) string {
	found := webAddress.FindAllString(output, -1)
	for i := len(found) - 1; i >= 0; i-- {
		if link := strings.TrimRight(found[i], ".,;:!"); isWebAddress(link) {
			return link
		}
	}
	return ""
}

// isWebAddress accepts only http and https links, because the page turns the
// preview into a link people click.
func isWebAddress(link string) bool {
	u, err := url.Parse(link)
	return err == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Host != ""
}
