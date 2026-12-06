package harness

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"
)

// agentRunAdapter runs a ticket on AgentRun Cloud. Unlike the gateway, which
// is Atrui's own loop talking to a chat server, here AgentRun runs the whole
// agent: Atrui creates an agent there, starts a run with a spending cap, waits
// for it, and brings the finished files back.
//
// Money is handled in three steps, so a ceiling can never be passed:
//
//  1. before anything is sent, the run's spending cap is set aside from the
//     account's budget (RunMeter.ReserveRun), and that amount is the cap given
//     to AgentRun;
//  2. AgentRun stops the run at the cap by itself;
//  3. when the run ends, the real cost AgentRun reports replaces the reserved
//     amount. A cost AgentRun does not report is booked at the full cap.
type agentRunAdapter struct {
	client *http.Client
	agents *agentCache

	limitsMu sync.Mutex
	limits   map[string]arLimits // by AgentRun address: the limits are the service's, not the key's

	// Timings. They are fields so that tests can make them tiny.
	pollMin, pollMax time.Duration // how often to look at a run
	filesWait        time.Duration // how long to wait for a run's files to be copied
	cancelWait       time.Duration // how long a cancel may take after a shutdown
	retry            retryPolicy   // how long a call is repeated when AgentRun is unavailable
	settleWait       time.Duration // how long to wait for AgentRun to settle a run's charge
	settleEvery      time.Duration // how often to look while waiting
}

func newAgentRunAdapter() *agentRunAdapter {
	return &agentRunAdapter{
		client:     &http.Client{Timeout: 2 * time.Minute},
		agents:     newAgentCache(),
		limits:     map[string]arLimits{},
		pollMin:    500 * time.Millisecond,
		pollMax:    5 * time.Second,
		filesWait:  time.Minute,
		cancelWait: 10 * time.Second,
		retry:      defaultRetry,
		// The hosted service has been seen to settle within about a minute.
		settleWait:  10 * time.Second,
		settleEvery: 2 * time.Second,
	}
}

func (*agentRunAdapter) Agent() Agent { return AgentAgentRun }

const (
	// minRunCapUSD is the least a run may be started with. The hosted AgentRun
	// service refuses a cheaper one outright ("max_cost_usd of $0.10 is below
	// the $1.00 minimum"), whatever the model costs, so a configured cap below
	// this is raised to it. Only the money a run really uses is billed; the cap
	// is a ceiling, not a price.
	minRunCapUSD = 1.00
	// maxPollFailures is how many reads of a run may fail one after another
	// before Atrui gives up on it and cancels it.
	maxPollFailures = 5
	// maxOutput keeps the agent's final answer to a readable length.
	maxOutput = 4000
)

// agentTools are the tools an AgentRun agent is given. They are the ones that
// need nothing set up on AgentRun's side. The shell tool is left out on
// purpose: it needs a sandbox, and the ticket's acceptance command is run
// here, on the real worktree, anyway.
var agentTools = []string{"read", "write", "edit"}

// agentInstructions are the agent's standing orders. Each ticket's own text
// comes with the run. If this text changes, the agent's id changes too (it is
// derived from the whole definition), so a new version is created instead of
// quietly editing an old one.
const agentInstructions = `You are a careful software engineer working on one ticket for Atrui, a tool that runs coding agents.

Your task is the ticket text you are given. The files you may change are named in it as its file scope, and they are in your work folder. A file called ATRUI_CONTEXT.md lists other files of the project for reading only: never edit it. If it includes a BRAND_KIT.md, follow its colours, fonts and tone in any screen, page or message you write. Change only files inside the file scope; anything else you write is thrown away.

Write complete, working files. Keep the code clear and simple. You cannot run the project's tests; they are run for you afterwards, and your work is accepted only if they pass, so read the existing code and tests carefully first.

Do not ask questions. If something is unclear, choose the simplest reasonable reading and say so. When you are done, reply with a short plain summary of what you changed.`

// Execute implements Adapter.
func (a *agentRunAdapter) Execute(ctx context.Context, req Request) (Result, error) {
	started := time.Now()
	j, err := a.newJob(req)
	if err != nil {
		return Result{}, fmt.Errorf("%w: %v", ErrInvalidRequest, err)
	}
	res, err := j.run(ctx)
	res.Duration = time.Since(started)
	return res, err
}

// agentRunJob is the state of one ticket's run.
type agentRunJob struct {
	a      *agentRunAdapter
	req    Request
	client *arClient
	def    agentDefinition
	cap    RunReservation // set once money is reserved
	agent  string         // the id AgentRun gave the agent; runs are started on this
	last   arRun          // the run as last read; empty until it starts

	settleReads  int           // reads made while waiting for the charge to settle
	settleWaited time.Duration // how long that took
}

func (a *agentRunAdapter) newJob(req Request) (*agentRunJob, error) {
	client, err := newARClient(a.client, req.Endpoint, req.APIKey)
	if err != nil {
		return nil, err
	}
	client.retry = a.retry
	return &agentRunJob{a: a, req: req, client: client, def: definitionFor(req.Model, req.APIKey)}, nil
}

// definitionFor builds one account's agent for a model. The id has two parts: a
// short fingerprint of everything in the definition, and one of the account's
// key. The second part matters because AgentRun keeps agent ids unique across
// all of its customers but shows each account only its own agents: with a
// shared id, the first account takes it and every other one is told the agent
// "already exists" and then "not found". Only a few bytes of a hash are used,
// so the key cannot be worked back from the id.
func definitionFor(model, apiKey string) agentDefinition {
	fingerprint := sha256.Sum256([]byte(strings.Join([]string{model, agentInstructions, strings.Join(agentTools, ",")}, "\x00")))
	account := sha256.Sum256([]byte("atrui-agent-account\x00" + apiKey))
	return agentDefinition{
		ID:           "atrui-coder-" + hex.EncodeToString(fingerprint[:6]) + "-" + hex.EncodeToString(account[:6]),
		Version:      1,
		Name:         "Atrui coder",
		Description:  "Edits the files of one ticket. Created and used by Atrui.",
		Instructions: agentInstructions,
		Skills:       []string{},
		Tools:        agentTools,
		Model:        model,
	}
}

// run is the whole life of one ticket's run.
func (j *agentRunJob) run(ctx context.Context) (Result, error) {
	limits := j.req.Limits.withDefaults()
	want := max(limits.MaxCostUSD, minRunCapUSD)
	reservation, err := j.req.RunMeter.ReserveRun(want, minRunCapUSD)
	switch {
	case errors.Is(err, ErrBudgetExhausted):
		res := failure("the account has no budget left for a run")
		res.BudgetExhausted = true
		return res, nil
	case err != nil:
		return Result{}, fmt.Errorf("reserve budget: %w", err)
	}
	j.cap = reservation

	if err := j.ensureAgent(ctx); err != nil {
		return j.beforeStart(ctx, "create the agent", err)
	}
	up, err := gatherUploads(j.req.WorkDir, j.req.FileScope)
	if err != nil {
		reservation.Cancel()
		return failure("could not read the worktree: " + err.Error()), nil
	}
	up = up.fitTo(j.a.limitsFor(ctx, j.client).MaxFilesPerRun, j.req.Prompt)
	j.req.OnProgress.report(Progress{Kind: ProgressStep, Step: "Sending the task's files"})
	fileIDs, inline, err := j.sendFiles(ctx, up)
	if err != nil {
		return j.beforeStart(ctx, "send the ticket's files", err)
	}

	started, err := j.start(ctx, runRequest{
		Input:      map[string]any{"content": runInput(j.req, up, inline)},
		FileIDs:    fileIDs,
		MaxCostUSD: reservation.MaxCostUSD(),
	})
	if err != nil {
		return j.beforeStart(ctx, "start the run", err)
	}
	j.last = started
	j.req.OnProgress.report(Progress{Kind: ProgressStep, Step: "Agent is working"})

	// From here on a run exists and may be costing money, so every way out
	// goes through finish, which books what it cost.
	final, waitErr := j.wait(ctx)
	return j.finish(ctx, final, waitErr, up)
}

// cacheKey identifies one agent on one account. It is a fingerprint, so the
// key itself is never kept as text.
func (j *agentRunJob) cacheKey() string {
	sum := sha256.Sum256([]byte(strings.Join([]string{j.client.base, j.client.key, j.def.ID}, "\x00")))
	return hex.EncodeToString(sum[:])
}

// ensureAgent makes sure the agent exists and remembers the id AgentRun knows
// it by. Agents are created once per account and model, however many tickets
// start together.
func (j *agentRunJob) ensureAgent(ctx context.Context) error {
	id, err := j.a.agents.ensure(j.cacheKey(), func() (string, error) { return j.client.createAgent(ctx, j.def) })
	if err == nil {
		j.agent = id
	}
	return err
}

// sendFiles gets the ticket's files to the run. They are normally uploaded
// (POST /files). When that service is down even after retries, or this
// AgentRun does not offer it, the files go inside the run's own text instead
// (inline = true), so a ticket is not lost to an outage of a side service.
func (j *agentRunJob) sendFiles(ctx context.Context, up uploads) (ids []string, inline bool, err error) {
	ids, err = sendUploads(ctx, j.client, up)
	if err == nil {
		return ids, false, nil
	}
	var api *arError
	if !errors.As(err, &api) || !(api.transient() || api.Status == http.StatusNotImplemented) || !up.fitsInline() {
		return nil, false, err
	}
	return nil, true, nil
}

// start starts the run. A network failure is tried once more with the same
// idempotency key: if the first try did reach AgentRun, the second answers
// with that same run instead of starting another.
//
// A "404 not_found" means AgentRun does not know the agent under that id (it
// was removed, or the remembered id is stale). The agent is then looked up or
// created afresh, once, and the run is started again.
func (j *agentRunJob) start(ctx context.Context, body runRequest) (arRun, error) {
	key := idempotencyKey()
	run, err := j.startOnce(ctx, body, key)
	var api *arError
	if errors.As(err, &api) && api.Status == http.StatusNotFound && ctx.Err() == nil {
		j.a.agents.forget(j.cacheKey())
		if err := j.ensureAgent(ctx); err != nil {
			return arRun{}, err
		}
		run, err = j.startOnce(ctx, body, key)
	}
	return run, err
}

func (j *agentRunJob) startOnce(ctx context.Context, body runRequest, key string) (arRun, error) {
	run, err := j.client.createRun(ctx, j.agent, body, key)
	var api *arError
	if err != nil && !errors.As(err, &api) && ctx.Err() == nil {
		run, err = j.client.createRun(ctx, j.agent, body, key)
	}
	return run, err
}

// beforeStart ends a ticket that failed before any run existed. Nothing was
// spent, so the reserved money goes back.
func (j *agentRunJob) beforeStart(ctx context.Context, doing string, err error) (Result, error) {
	j.cap.Cancel()
	if ctx.Err() != nil {
		return interruptedRun(ctx.Err())
	}
	return j.apiFailure(doing, err), nil
}

// apiFailure turns an error from AgentRun into the outcome the caller needs:
// a rate limit (move to another account), an empty wallet (park this account),
// or an ordinary failure with a message that says what to check.
func (j *agentRunJob) apiFailure(doing string, err error) Result {
	var api *arError
	if !errors.As(err, &api) {
		return failure(fmt.Sprintf("could not %s: %v", doing, err))
	}
	res := failure(fmt.Sprintf("could not %s: %v", doing, api))
	switch {
	case api.transient():
		res.Unavailable, res.RetryAfter = true, api.RetryAfter
		res.Summary = fmt.Sprintf("AgentRun cannot answer right now, even after retrying: could not %s: %v", doing, api)
	case api.rateLimited():
		res.RateLimited, res.RetryAfter = true, api.RetryAfter
		res.Summary = "the AgentRun rate limit was hit (429)"
	case api.outOfMoney():
		res.BudgetExhausted = true
		res.Summary = "AgentRun says the account is out of credit or at a spending cap: " + api.Message
	case api.Status == http.StatusUnauthorized || api.Status == http.StatusForbidden:
		res.KeyRefused = true
		res.Summary += " (check the account's key)"
	case j.def.Model != "" && (api.Status == http.StatusBadRequest || api.Status == http.StatusUnprocessableEntity || api.Code == "agent_not_runnable"):
		res.Summary += fmt.Sprintf(" (the agent asks for the model %q; if the answer names the model, this AgentRun server may not accept a model on an agent)", j.def.Model)
	}
	return res
}

// wait follows the run until it ends or waits for a person. Reads that fail
// are tried again a few times, because the run itself carries on regardless.
func (j *agentRunJob) wait(ctx context.Context) (arRun, error) {
	run, failures := j.last, 0
	for !run.ended() && !run.waitingForPerson() {
		pause := clamp(time.Duration(run.PollAfterMS)*time.Millisecond, j.a.pollMin, j.a.pollMax)
		select {
		case <-ctx.Done():
			return run, ctx.Err()
		case <-time.After(pause):
		}

		next, err := j.client.getRun(ctx, run.RunID)
		if err != nil {
			if ctx.Err() != nil {
				return run, ctx.Err()
			}
			if failures++; failures >= maxPollFailures {
				return run, fmt.Errorf("lost contact with AgentRun: %w", err)
			}
			var api *arError
			if errors.As(err, &api) && api.rateLimited() {
				run.PollAfterMS = int(clamp(api.RetryAfter, j.a.pollMin, 10*time.Second) / time.Millisecond)
			}
			continue
		}
		failures, run, j.last = 0, next, next
	}
	return run, nil
}

// finish ends the ticket: it deals with how the run ended, books the cost and
// brings back the files.
func (j *agentRunJob) finish(ctx context.Context, run arRun, waitErr error, up uploads) (Result, error) {
	var res Result
	switch {
	case waitErr != nil && ctx.Err() != nil:
		j.stopRemote(run)
		summary := "the run was interrupted by a shutdown"
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			summary = "the run timed out"
		}
		return j.settleAnd(ctx, failure(summary), interruptedErr(ctx.Err()))
	case waitErr != nil:
		j.stopRemote(run)
		res = failure(waitErr.Error())
	case run.waitingForPerson():
		res = j.stoppedForPerson(run)
		j.stopRemote(run)
	case run.Status == runCompleted:
		res = j.bringBack(ctx, run, up)
	case run.Status == runFailed:
		res = j.failedRun(run)
	default:
		res = failure("the run was cancelled on AgentRun")
	}
	return j.settleAnd(ctx, res, nil)
}

// bringBack copies the finished files into the worktree.
func (j *agentRunJob) bringBack(ctx context.Context, run arRun, up uploads) Result {
	j.req.OnProgress.report(Progress{Kind: ProgressStep, Step: "Bringing the finished files back"})
	report, err := fetchChangesRestoring(ctx, j.client, run.RunID, j.req.WorkDir, j.req.FileScope, up.unsent, j.a.filesWait, j.a.pollMin, j.req.OnProgress, up.marks)
	if err != nil {
		return failure("the run finished but its files could not be brought back: " + err.Error())
	}
	res := Result{Success: true, Summary: "AgentRun finished the ticket: " + report.String()}
	res.Output = shorten(finalAnswer(run), maxOutput)
	if len(up.redacted) > 0 {
		res.Output += "\n" + describeRedacted(up.redacted)
	}
	return res
}

// failedRun explains a run that AgentRun ended as failed.
func (j *agentRunJob) failedRun(run arRun) Result {
	e := run.Error
	if e == nil {
		return failure("the run failed on AgentRun, which gave no reason")
	}
	res := failure(fmt.Sprintf("the run failed on AgentRun (%s): %s", e.Code, e.Message))
	if len(e.NextAction) > 0 && string(e.NextAction) != "null" {
		res.Summary += " [AgentRun suggests: " + shorten(string(e.NextAction), 300) + "]"
	}
	switch {
	case e.Code == "insufficient_credits":
		res.BudgetExhausted = true
	case e.Code == "spend_cap_reached" && e.Limit == "requests":
		res.Tripped = "turns"
	case e.Code == "spend_cap_reached":
		res.Tripped = "cost"
	}
	return res
}

// stoppedForPerson handles a run that stopped to ask someone something. Nobody
// is there to answer, so the run is cancelled. Reaching the spending cap is
// the one expected case, and is reported as the safety limit it is.
func (j *agentRunJob) stoppedForPerson(run arRun) Result {
	p := run.Pending
	if p == nil {
		return failure("the run stopped to wait for a person, and no one is there to answer")
	}
	switch p.Kind {
	case "budget":
		res := failure(fmt.Sprintf("the run reached its spending cap of $%.2f and was stopped", j.cap.MaxCostUSD()))
		res.Tripped = "cost"
		return res
	case "question":
		return failure("the agent stopped to ask a question, and no one is there to answer: " + shorten(p.Question, 300))
	case "approval":
		return failure(fmt.Sprintf("the agent asked permission to use the tool %q, and no one is there to answer", p.Tool))
	}
	return failure(fmt.Sprintf("the run stopped to wait for a person (%s), and no one is there to answer", p.Kind))
}

// stopRemote asks AgentRun to stop a run that Atrui is giving up on, and reads
// it once more so the final cost is known. It uses a fresh time limit, because
// the run's own may be what ran out.
func (j *agentRunJob) stopRemote(run arRun) {
	if run.RunID == "" {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), j.a.cancelWait)
	defer cancel()
	if err := j.client.cancelRun(ctx, run.RunID); err != nil {
		return
	}
	if latest, err := j.client.getRun(ctx, run.RunID); err == nil {
		j.last = latest
	}
}

// settleAnd books the run's cost and completes the result with the figures. It
// reads them from the run as last seen (j.last). err is passed through, so a
// shutdown can still be reported after the money was booked.
func (j *agentRunJob) settleAnd(ctx context.Context, res Result, err error) (Result, error) {
	run := j.awaitSettled(ctx)
	usage := usageOf(run.Cost.Tokens)
	// A cost AgentRun does not report is never taken to be zero: the whole cap
	// is booked instead, which can only over-count.
	cost := j.cap.MaxCostUSD()
	switch {
	case run.Cost.released():
		cost = 0 // AgentRun says nothing was charged
	case run.Cost.USD != nil && run.Cost.final():
		cost = *run.Cost.USD
	case run.RunID != "":
		// The cost is not final yet (still held, or unknown). The cap stays
		// booked for now and is replaced when AgentRun settles. Said last in
		// the summary, with exactly what AgentRun showed, so what the agent
		// itself reported comes first.
		res.Summary = strings.TrimSpace(res.Summary + fmt.Sprintf(" [charge not settled after %d reads over %s: AgentRun showed %s; the cap is held until it settles]",
			j.settleReads, j.settleWaited.Round(time.Second), run.Cost.describe()))
	}
	booked, settleErr := j.bookCost(&res, run, cost, usage)
	if settleErr != nil {
		res.Summary += " (the ledger could not record the cost: " + settleErr.Error() + ")"
		booked = cost
	}
	res.CostUSD, res.Usage, res.RemoteRunID = booked, usage, run.RunID
	if run.Cost.Tokens != nil && run.Cost.Tokens.Requests > 0 {
		res.Turns = run.Cost.Tokens.Requests
	} else {
		res.Turns = 1
	}
	return res, err
}

// bookCost records what the run cost. A cost that is not final yet is parked:
// the cap stays on the books and is settled later from AgentRun's own figure,
// so the ticket does not wait for it. If parking is impossible the full cap is
// booked as the final cost, which can only over-count.
func (j *agentRunJob) bookCost(res *Result, run arRun, cost float64, usage Usage) (float64, error) {
	if run.RunID != "" && !run.Cost.final() {
		if err := j.cap.Park(run.RunID, usage); err == nil {
			res.ChargePending = true
			return j.cap.MaxCostUSD(), nil
		}
	}
	return j.cap.SettleRun(cost, usage)
}

// usageOf reads AgentRun's token counts. Its "input" is taken as the fresh part
// of the prompt, and cached tokens are added to get the whole prompt. This is
// for the record only; the dollar cost AgentRun reports is what is booked.
func usageOf(t *arTokens) Usage {
	if t == nil {
		return Usage{}
	}
	return Usage{PromptTokens: t.Input + t.CacheRead + t.CacheWrite, CompletionTokens: t.Output, CachedTokens: t.CacheRead}
}

func finalAnswer(run arRun) string {
	if run.Result != nil && run.Result.FinalAnswer != nil {
		return *run.Result.FinalAnswer
	}
	return ""
}

// runInput is the text the run starts from: the ticket, and a note on where
// things are in the work folder.
func runInput(req Request, up uploads, inline bool) string {
	var b strings.Builder
	b.WriteString(req.Prompt)
	b.WriteString("\n\n---\nAbout your work folder:\n")
	if len(req.FileScope) > 0 {
		fmt.Fprintf(&b, "- You may change only these files and folders: %s.\n", strings.Join(req.FileScope, ", "))
	}
	switch {
	case inline:
		b.WriteString(inlineFiles(up))
		b.WriteString(unsentNote(up))
	case len(up.scoped) > 0 || len(up.context) > 0:
		if len(up.scoped) > 0 {
			names := make([]string, len(up.scoped))
			for i, f := range up.scoped {
				names[i] = f.rel
			}
			fmt.Fprintf(&b, "- These of them already exist and are in your work folder now: %s.\n", strings.Join(names, ", "))
		}
		if len(up.context) > 0 {
			fmt.Fprintf(&b, "- %s holds the project's other files, for reading only.\n", contextFileName)
		}
		b.WriteString(unsentNote(up))
	}
	if req.Check != "" {
		fmt.Fprintf(&b, "- When you finish, this command is run to accept your work (you cannot run it): %s\n", req.Check)
	}
	// AgentRun's published contract has no reasoning setting that has been
	// confirmed with a live call, so the level is passed as an instruction.
	if req.Reasoning != "" {
		fmt.Fprintf(&b, "- Reasoning effort for this ticket: %s.\n", req.Reasoning)
	}
	return b.String()
}

// failure is a finished-but-unsuccessful result.
func failure(summary string) Result { return Result{Summary: summary, ExitCode: 1} }

// interruptedRun and interruptedErr follow the gateway's convention: a time
// limit is an ordinary failure; a shutdown is passed up as an error.
func interruptedRun(err error) (Result, error) {
	if errors.Is(err, context.DeadlineExceeded) {
		return failure("the run timed out"), nil
	}
	return Result{}, err
}

func interruptedErr(err error) error {
	if errors.Is(err, context.DeadlineExceeded) {
		return nil
	}
	return err
}

func clamp(d, low, high time.Duration) time.Duration {
	return min(max(d, low), high)
}

// agentCache remembers which agents are known to exist, so each is created
// once however many tickets start at the same moment.
type agentCache struct {
	mu    sync.Mutex
	known map[string]string // key -> the id AgentRun gave the agent
	locks map[string]*sync.Mutex
}

func newAgentCache() *agentCache {
	return &agentCache{known: map[string]string{}, locks: map[string]*sync.Mutex{}}
}

// forget drops what is remembered about an agent, so the next ensure makes
// sure of it again.
func (c *agentCache) forget(key string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.known, key)
}

// ensure runs create unless this agent is already known, and returns the
// agent's id. Callers asking for the same agent at the same time wait for one
// creation; a failed creation is not remembered, so the next ticket tries again.
func (c *agentCache) ensure(key string, create func() (string, error)) (string, error) {
	c.mu.Lock()
	lock := c.locks[key]
	if lock == nil {
		lock = &sync.Mutex{}
		c.locks[key] = lock
	}
	c.mu.Unlock()

	lock.Lock()
	defer lock.Unlock()
	c.mu.Lock()
	id, done := c.known[key]
	c.mu.Unlock()
	if done {
		return id, nil
	}
	id, err := create()
	if err != nil {
		return "", err
	}
	c.mu.Lock()
	c.known[key] = id
	c.mu.Unlock()
	return id, nil
}

// inlineFiles writes the ticket's existing files into the run's message, for
// the case where the file upload service could not be used. Each file is
// fenced with more backticks than any line of it contains, so its own text can
// never end the fence early.
func inlineFiles(up uploads) string {
	var b strings.Builder
	b.WriteString("- The file upload service was not available, so the project's other files are not in your work folder. ")
	if len(up.scoped) == 0 {
		b.WriteString("None of the files you may change exist yet; create them.\n")
		return b.String()
	}
	b.WriteString("These of your files already exist; their current text follows. Write each file you change in full, at the same path in your work folder.\n")
	for _, f := range up.scoped {
		fence := fenceFor(string(f.data))
		fmt.Fprintf(&b, "\nFile %s:\n%s\n%s\n%s\n", f.rel, fence, strings.TrimSuffix(string(f.data), "\n"), fence)
	}
	return b.String()
}

// fenceFor returns a run of backticks longer than any run inside text.
func fenceFor(text string) string {
	longest, run := 2, 0
	for _, r := range text {
		if r == '`' {
			run++
			longest = max(longest, run)
		} else {
			run = 0
		}
	}
	return strings.Repeat("`", longest+1)
}

// unsentNote tells the agent about files it may change that could not be
// sent, because a run may carry only so many files.
func unsentNote(up uploads) string {
	if len(up.unsent) == 0 {
		return ""
	}
	return fmt.Sprintf("- These files also exist in your file scope but could not be sent, because a run may carry only a limited number of files: %s. Do not create or overwrite files with these names (anything written under them is thrown away); put new code in new files.\n", strings.Join(up.unsent, ", "))
}

// limitsFor returns AgentRun's limits, asking once per address. When they
// cannot be read, the known hosted figure is used for this run and the question
// is asked again next time, so a run still starts.
func (a *agentRunAdapter) limitsFor(ctx context.Context, c *arClient) arLimits {
	a.limitsMu.Lock()
	known, ok := a.limits[c.base]
	a.limitsMu.Unlock()
	if ok {
		return known
	}
	read, err := c.readLimits(ctx)
	if err != nil {
		return arLimits{MaxFilesPerRun: defaultMaxFiles}
	}
	if read.MaxFilesPerRun <= 0 {
		read.MaxFilesPerRun = defaultMaxFiles
	}
	a.limitsMu.Lock()
	a.limits[c.base] = read
	a.limitsMu.Unlock()
	return read
}

// awaitSettled reads the run until AgentRun has settled what it costs, then
// returns it. This takes a short while after the run ends, because the hosted
// service first holds the whole cap and settles to the real charge afterwards.
// It stops waiting on a shutdown or after settleWait; either way the run as
// last read is used, and an unsettled cost is booked at the full cap.
func (j *agentRunJob) awaitSettled(ctx context.Context) arRun {
	run := j.last
	if run.RunID == "" || run.Cost.final() {
		return run
	}
	began := time.Now()
	defer func() { j.settleWaited = time.Since(began) }()
	deadline := began.Add(j.a.settleWait)
	for time.Now().Before(deadline) {
		select {
		case <-ctx.Done():
			return run
		case <-time.After(j.a.settleEvery):
		}
		next, err := j.client.getRun(ctx, run.RunID)
		j.settleReads++
		if err != nil {
			continue
		}
		run, j.last = next, next
		if run.Cost.final() {
			break
		}
	}
	return run
}
