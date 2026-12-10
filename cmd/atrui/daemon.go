package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/koryei/atrui/internal/bus"
	"github.com/koryei/atrui/internal/contract"
)

// daemon answers the commands agents and people type ("atrui contract",
// "atrui lock", ...). It knows which project each request is about and passes
// it to that project's work loop. The bus itself knows nothing about this.
type daemon struct {
	bus bus.Bus

	// fleet is the running swarm. It is set once the work loops exist, and it
	// is what an attached screen reads and acts through.
	fleet *fleet

	mu       sync.Mutex
	projects map[string]*projectRun
}

// projectRun is one project's work loop plus its cached package contracts.
type projectRun struct {
	name      string
	dir       string
	orch      *orchestrator
	contracts contract.Cache
	// baseline remembers which commit's tests already passed.
	baseline baselineMemo
}

func newDaemon(b bus.Bus) *daemon {
	return &daemon{bus: b, projects: map[string]*projectRun{}}
}

func (d *daemon) add(p *projectRun) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.projects[p.name] = p
}

// project finds the project a request is about. A request without a project
// is accepted when only one project is running.
func (d *daemon) project(name string) (*projectRun, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if p, ok := d.projects[name]; ok {
		return p, nil
	}
	if name == "" && len(d.projects) == 1 {
		for _, p := range d.projects {
			return p, nil
		}
	}
	return nil, fmt.Errorf("the daemon does not run a project named %q (set ATRUI_PROJECT)", name)
}

// register connects every agent command to its handler. The owner-only screen
// operations are deliberately not here: they live on the control socket (see
// registerScreen), whose path agents are never told, so a local agent or test
// cannot submit goals or read the screen through the agent socket.
func (d *daemon) register(s bus.Server) {
	s.Handle("contract", d.handleContract)
	s.Handle("lock", d.handleLock)
	s.Handle("emit", d.handleEmit)
	s.Handle("ping", d.handlePing)
	s.Handle("done", d.handleDone)
}

// collab adds a line to the agent-to-agent feed. It is a no-op for a request
// that comes from no ticket (a person typing the command by hand).
func (d *daemon) collab(p *projectRun, req bus.Request, from, to, text string) {
	if req.Ticket == "" {
		return
	}
	p.orch.collab(req.Ticket, from, to, text)
}

func (d *daemon) handleContract(_ context.Context, req bus.Request) (string, error) {
	p, err := d.project(req.Project)
	if err != nil {
		return "", err
	}
	me := agentName(req.Ticket)
	if len(req.Args) == 0 {
		d.collab(p, req, me, orchestratorName, "Asked which package interfaces exist")
		return strings.Join(p.contracts.Packages(), "\n"), nil
	}
	d.collab(p, req, me, orchestratorName, "Requested the "+req.Args[0]+" interface")
	out, err := p.contracts.Get(req.Args[0])
	if err == nil {
		d.collab(p, req, orchestratorName, me, "Shared the "+req.Args[0]+" contract")
	}
	return out, err
}

// handleLock says whether a file is free or held by another ticket's worktree.
func (d *daemon) handleLock(_ context.Context, req bus.Request) (string, error) {
	p, err := d.project(req.Project)
	if err != nil {
		return "", err
	}
	if len(req.Args) != 1 {
		return "", errors.New("usage: atrui lock <filepath>")
	}
	me := agentName(req.Ticket)
	for _, c := range p.orch.env.CheckScope([]string{req.Args[0]}) {
		if c.HeldBy != req.Ticket { // your own claim is not a conflict
			d.collab(p, req, agentName(c.HeldBy), me, c.Path+" is in use here, wait or pick another file")
			return "", fmt.Errorf("%s is in use by ticket %s", c.Path, c.HeldBy)
		}
	}
	d.collab(p, req, me, orchestratorName, "Checked that "+req.Args[0]+" is free to change")
	return "free: " + req.Args[0], nil
}

func (d *daemon) handleEmit(_ context.Context, req bus.Request) (string, error) {
	if len(req.Args) < 1 {
		return "", errors.New(`usage: atrui emit <event> "<message>"`)
	}
	msg := ""
	if len(req.Args) > 1 {
		msg = strings.Join(req.Args[1:], " ")
	}
	ev, err := d.bus.Publish(bus.Event{Type: req.Args[0], Project: req.Project, Ticket: req.Ticket, Message: msg})
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("event %d recorded", ev.ID), nil
}

func (d *daemon) handlePing(ctx context.Context, req bus.Request) (string, error) {
	p, err := d.project(req.Project)
	if err != nil {
		return "", err
	}
	question := req.Params["ask"]
	if strings.TrimSpace(question) == "" {
		return "", errors.New(`usage: atrui ping --ask "<question>"`)
	}
	me := agentName(req.Ticket)
	d.collab(p, req, me, orchestratorName, "Asked: "+shorten(question, 120))
	answer, err := p.orch.askOrchestrator(ctx, req.Ticket, question)
	if err == nil {
		d.collab(p, req, orchestratorName, me, "Answered the question")
	}
	return answer, err
}

// handleDone checks a worker's finished work. The merge itself follows when the
// worker's run ends; here the agent learns at once whether it would be accepted.
func (d *daemon) handleDone(ctx context.Context, req bus.Request) (string, error) {
	p, err := d.project(req.Project)
	if err != nil {
		return "", err
	}
	msg := strings.TrimSpace(req.Params["msg"])
	if err := validateCommitSummary(msg); err != nil {
		return "", err
	}
	me := agentName(req.Ticket)
	d.collab(p, req, me, qaName, "Handed off “"+msg+"” for checking")
	if err := p.orch.verifyTicket(ctx, req.Ticket); err != nil {
		d.collab(p, req, qaName, me, "Found a problem: "+firstLine(err.Error()))
		return "", err
	}
	d.collab(p, req, qaName, me, "Checks passed")
	p.orch.finished.set(req.Ticket, msg)
	return "checks passed; Atrui will merge this ticket when your run ends", nil
}

// validateCommitSummary keeps worker commit messages short (at most 12 words).
func validateCommitSummary(msg string) error {
	if msg == "" {
		return errors.New(`usage: atrui done --msg "<summary of at most 12 words>"`)
	}
	if n := len(strings.Fields(msg)); n > 12 {
		return fmt.Errorf("the summary has %d words; use at most 12", n)
	}
	return nil
}

// verifyTicket runs gofmt, go vet (Go projects) and the ticket's acceptance
// command inside the ticket's worktree and reports the first failure.
func (o *orchestrator) verifyTicket(ctx context.Context, ticketID string) error {
	for _, e := range o.env.ListEnvs() {
		if e.TicketID != ticketID {
			continue
		}
		return o.verifyIn(ctx, e.ID, e.Path, ticketID)
	}
	return fmt.Errorf("ticket %q has no workspace; is it running?", ticketID)
}

func (o *orchestrator) verifyIn(ctx context.Context, envID, dir, ticketID string) error {
	if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
		res, err := o.env.RunCmd(ctx, envID, "gofmt", "-l", ".")
		if err != nil {
			return err
		}
		if out := strings.TrimSpace(res.Stdout); out != "" {
			return fmt.Errorf("gofmt: these files need formatting:\n%s", out)
		}
		if res, err = o.env.RunCmd(ctx, envID, "go", "vet", "./..."); err != nil || res.ExitCode != 0 {
			return fmt.Errorf("go vet failed:\n%s", tailOf(res.Stdout+res.Stderr, 800))
		}
	}
	for _, t := range o.ticketList() {
		if t.ID == ticketID && t.AcceptanceCmd != "" {
			res, err := o.env.RunCmd(ctx, envID, shellName(), shellArgs(t.AcceptanceCmd)...)
			if err != nil || res.ExitCode != 0 {
				return fmt.Errorf("acceptance command failed:\n%s", tailOf(res.Stdout+res.Stderr, 800))
			}
		}
	}
	return nil
}
