package main

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"sync"

	"github.com/koryei/atrui/internal/bus"
	"github.com/koryei/atrui/internal/contract"
	"github.com/koryei/atrui/internal/kpi"
	"github.com/koryei/atrui/internal/profile"
	"github.com/koryei/atrui/internal/projects"
)

// Pass 7 defaults: finished work lands on "stage", and every ten green
// commits a pull request moves it to main. Workers answer in at most 2048
// tokens. Which model a ticket runs on is the pool's routing rule: cheap
// first, Sol for complex work and second tries, Astra for third tries and
// moonshot projects.
const (
	stageBranch            = "stage"
	promoteEvery           = 10
	workerCompletionTokens = 2048
)

// fleet is everything one daemon runs: the shared pool, one work loop per
// project, the event log and the command socket.
type fleet struct {
	primary *app
	runs    []*projectRun
	bus     bus.Bus
	server  bus.Server
	// control is the owner-only socket (screen.*); agents never learn its path.
	control bus.Server
	// ctx is the daemon's lifetime: goals being planned stop with it.
	ctx context.Context
	// swarm is the live picture of the agents at work, fed from the event log.
	swarm *swarmTracker
	// dir is the folder the daemon was started in; invite links and the
	// dashboard address are kept under it.
	dir string
	// ownerName is how the person at this computer is named on goals and in
	// the list of who is online ("Owner" when git does not know their name).
	ownerName string
	// timeline holds the saved keyframes that make up each goal's replay. It
	// is nil when the daemon runs without one.
	timeline kpi.Timeline
	// ipc watches how fast the daemon's own socket answers.
	ipc *bus.LatencyMonitor
	// recoveries are goals that could not start because the project's own
	// tests already fail, waiting for a person to choose a way out.
	recoveries recoveryBook
	// gates holds a per-goal check that stands in for the project's usual one,
	// used while a repair goal fixes tests that are already broken.
	gateMu sync.Mutex
	gates  map[string]string
}

// projectsToRun lists the projects of this daemon: the registered ones, or
// the single project in dir when none are registered.
func projectsToRun(dir string) ([]projects.Project, error) {
	reg, err := projects.Open("")
	if err != nil {
		return nil, err
	}
	list, err := reg.List()
	if err != nil {
		return nil, err
	}
	if len(list) > 0 {
		return list, nil
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		return nil, err
	}
	return []projects.Project{{Name: filepath.Base(abs), Path: abs, Mode: projects.ModeStandard, Promote: projects.PromotePR}}, nil
}

// newFleet builds a work loop for every project over the primary app's pool.
func newFleet(primary *app, list []projects.Project, cfg orchestratorConfig, b bus.Bus, sock string, stage bool) (*fleet, error) {
	sw := &fleet{primary: primary, bus: b, swarm: newSwarmTracker()}
	sw.swarm.orchestratorModel = orchestratorModelOf(primary.pool.ListAccounts())
	accounts := len(primary.pool.ListAccounts()) > 0

	for _, p := range list {
		pa, err := appForProject(primary, p)
		if err != nil {
			return nil, fmt.Errorf("project %s: %w", p.Name, err)
		}
		if !stage {
			// Without a stage branch tickets are merged straight into main, so
			// the wrong branch is found now, not after a paid run.
			if err := requireMainBranch(p.Path); err != nil {
				return nil, fmt.Errorf("project %s: %w", p.Name, err)
			}
		}
		if p.DailyBudgetUSD > 0 {
			primary.pool.SetProjectDailyBudget(p.Name, p.DailyBudgetUSD)
		}
		cache, err := contract.New(p.Path)
		if err != nil {
			return nil, fmt.Errorf("project %s: %w", p.Name, err)
		}
		pc := cfg
		pc.pass7 = projectSettings(p, pa, cache, accounts, stage)
		pc.Bus, pc.SocketPath = b, sock
		run := &projectRun{name: p.Name, dir: p.Path, orch: newOrchestrator(pa, pc), contracts: cache}
		// A question asked from a chat channel is answered about the project
		// it was asked in, the same way the terminal answers it.
		name := p.Name
		run.orch.chat = func(ctx context.Context, text string) (string, bool, error) {
			out, err := sw.converse(ctx, name, text)
			if err != nil {
				return "", false, err
			}
			// A chat reply never starts a goal: a message from a phone is not
			// the place to begin work by accident.
			return out.Answer, out.Handled, nil
		}
		sw.runs = append(sw.runs, run)
	}
	return sw, nil
}

func appForProject(primary *app, p projects.Project) (*app, error) {
	if absSame(primary.dir, p.Path) {
		return primary, nil
	}
	return newSharedApp(p.Path, primary.pool)
}

func absSame(a, b string) bool {
	x, _ := filepath.Abs(a)
	y, _ := filepath.Abs(b)
	return x == y
}

// projectSettings turns a registered project into the work loop's Pass 7
// settings. Worker routing only applies when API accounts exist.
func projectSettings(p projects.Project, a *app, cache contract.Cache, accounts, stage bool) pass7 {
	s := pass7{PreviewCmd: p.PreviewCmd, PreviewURL: p.PreviewURL, Project: p.Name, Moonshot: p.Mode == projects.ModeMoonshot, DailyTargetUSD: p.DailyBudgetUSD}
	if stage {
		s.Stage, s.PromoteEvery, s.PromoteMode = stageBranch, promoteEvery, p.Promote
		if _, err := execRunner(context.Background(), p.Path, "git", "remote", "get-url", "origin"); err == nil {
			s.Remote = "origin"
		}
	}
	if stage && quickGateOn(p.Path) {
		// A large project is checked quickly per task and in full before a push.
		s.FullCheck, s.FullSetup = projectCheck(p.Path), projectSetup(p.Path)
	}
	// Refreshing also saves the profile for `atrui projects` and the dashboards.
	if prof, _, err := profile.Refresh(p.Path); err == nil {
		s.ProjectBrief = prof.Brief()
	}
	if accounts {
		s.Tiered = true
		s.WorkerCompletionTokens = workerCompletionTokens
		if prefix, err := buildPrefix(p.Path, p.RulesPath, cache); err == nil {
			s.SystemPrefix = prefix
		}
	}
	return s
}

// run starts the command sockets and every project's work loop, and returns
// when all loops have ended (when ctx ends, or they ran out of work). Two
// sockets listen: agentSock answers the commands an agent may run, controlSock
// the owner-only screen operations.
func (sw *fleet) run(ctx context.Context, agentSock, controlSock string) error {
	d := newDaemon(sw.bus)
	d.fleet = sw
	for _, r := range sw.runs {
		d.add(r)
	}
	srv, err := bus.Listen(agentSock)
	if err != nil {
		return fmt.Errorf("cannot listen for agent commands: %w", err)
	}
	control, err := bus.Listen(controlSock)
	if err != nil {
		srv.Close()
		return fmt.Errorf("cannot listen for owner commands: %w", err)
	}
	sw.server, sw.control = srv, control
	d.register(srv)
	d.registerScreen(control)
	bgCtx, stopBg := context.WithCancel(ctx)
	var bg sync.WaitGroup
	defer bg.Wait()
	defer srv.Close()
	defer control.Close()
	// Both command servers run under bgCtx and are joined by the deferred
	// bg.Wait above, so neither socket outlives the loops that use them.
	bg.Add(1)
	go func() {
		defer bg.Done()
		_ = srv.Serve(bgCtx)
	}()
	bg.Add(1)
	go func() {
		defer bg.Done()
		_ = control.Serve(bgCtx)
	}()

	bg.Add(1)
	go func() {
		defer bg.Done()
		sw.writePortfoliosOnMilestone(bgCtx)
	}()
	waitSwarm := sw.swarm.start(bgCtx, sw.bus)
	defer waitSwarm()
	defer stopBg()

	var wg sync.WaitGroup
	errs := make(chan error, len(sw.runs))
	for _, r := range sw.runs {
		wg.Add(1)
		go func() {
			defer wg.Done()
			errs <- r.orch.Run(ctx)
		}()
	}
	wg.Wait()
	close(errs)
	var all []error
	for e := range errs {
		all = append(all, e)
	}
	return errors.Join(all...)
}

// requireMainBranch fails unless the project's checkout is on main. Landing a
// finished ticket needs it, and finding out only after the agent has run would
// waste the money that run cost.
func requireMainBranch(dir string) error {
	out, err := execRunner(context.Background(), dir, "git", "branch", "--show-current")
	if err != nil {
		return err
	}
	if current := strings.TrimSpace(out); current != "main" {
		return fmt.Errorf("%s is on branch %q, but --no-stage merges into main: run `git checkout main` first", dir, current)
	}
	return nil
}
