package harness

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	mrand "math/rand/v2"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// This file is the plain conversation with AgentRun's /v2 web API: which
// address to call, what to send and how to read the answer. It holds no
// decisions about tickets or money; impl_agentrun.go does that.
//
// Everything here comes from AgentRun's own published API description and
// client libraries (github.com/Parcha-ai/agentrun). The routes used are:
//
//	POST /agents                       create an agent (its answer names the agent_id)
//	GET  /agents/{id}                  read an agent that already exists
//	GET  /capabilities                 the limits a run must stay within (files per run, ...)
//	POST /agents/{id}/runs             start a run on it
//	GET  /runs/{id}                    read the run (status, cost, answer)
//	POST /runs/{id}/cancel             stop a run
//	POST /files, PUT <upload url>      send a file the run can read
//	GET  /runs/{id}/files[/{path}]     list and fetch the files a run wrote

const (
	// maxJSONBytes is the most of an answer that is read. Real answers are a
	// few kilobytes; the limit only protects against a runaway server.
	maxJSONBytes = 4 << 20
	// maxErrorBytes is how much of an error answer is kept for messages.
	maxErrorBytes = 600
)

// retryPolicy says how a call is repeated when AgentRun answers 502, 503 or
// 504. These are "try again in a moment" answers: nothing was done, so asking
// again is safe. Every call that creates something carries an Idempotency-Key,
// so even a request that did get through would not be done twice.
type retryPolicy struct {
	retries int           // repeats after the first try
	base    time.Duration // the first wait; each next one is twice as long
	max     time.Duration // no single wait is longer than this
}

// defaultRetry waits about 1, 2 and 4 seconds (plus a little randomness) so a
// short outage is ridden out inside one call.
var defaultRetry = retryPolicy{retries: 3, base: time.Second, max: 30 * time.Second}

// wait is how long to pause before repeat number n (counting from 0). When
// AgentRun said how long to wait, that is used, within the maximum.
func (p retryPolicy) wait(n int, advised time.Duration) time.Duration {
	d := advised
	if d <= 0 {
		d = p.base << n
		d += time.Duration(mrand.Int64N(int64(d)/4 + 1)) // up to 25% extra, so accounts do not all come back together
	}
	return min(d, p.max)
}

// arClient is one account's connection: an address and a key.
type arClient struct {
	http  *http.Client
	base  string // ends in /v2, no trailing slash
	key   string
	retry retryPolicy
}

// normalizeAgentRunBase turns the configured address into the one requests go
// to. As AgentRun's own clients do, it adds /v2 when the address has no v2
// part, so both "https://api.agentrun.ai" and "https://api.agentrun.ai/v2" work.
func normalizeAgentRunBase(raw string) (string, error) {
	if err := checkEndpoint(raw); err != nil {
		return "", err
	}
	u, err := url.Parse(raw)
	if err != nil {
		return "", err
	}
	if u.RawQuery != "" || u.Fragment != "" {
		return "", errors.New("the AgentRun address must not contain a query or a fragment")
	}
	path := strings.TrimRight(u.Path, "/")
	hasV2 := false
	for _, part := range strings.Split(path, "/") {
		if part == "v2" {
			hasV2 = true
		}
	}
	if !hasV2 {
		path += "/v2"
	}
	u.Path, u.RawPath = path, ""
	return u.String(), nil
}

func newARClient(httpClient *http.Client, endpoint, key string) (*arClient, error) {
	base, err := normalizeAgentRunBase(endpoint)
	if err != nil {
		return nil, err
	}
	// The key must only ever travel to the address it was given for. A copy of
	// the client that refuses to follow redirects guarantees a redirect can
	// never carry it somewhere else.
	noRedirect := *httpClient
	noRedirect.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return &arClient{http: &noRedirect, base: base, key: key, retry: defaultRetry}, nil
}

// withRetry runs attempt, and runs it again after a pause while AgentRun keeps
// answering "unavailable" (see retryPolicy). Any other outcome, good or bad,
// is returned at once: a rate limit above all must reach the caller
// immediately so the next account can take over.
func (c *arClient) withRetry(ctx context.Context, attempt func() error) error {
	for n := 0; ; n++ {
		err := attempt()
		var api *arError
		if !errors.As(err, &api) || !api.transient() || n >= c.retry.retries {
			return err
		}
		timer := time.NewTimer(c.retry.wait(n, api.RetryAfter))
		select {
		case <-ctx.Done():
			timer.Stop()
			return err
		case <-timer.C:
		}
	}
}

// arError is an error answer from AgentRun. Its fields come from the error
// envelope every AgentRun error uses: {"error": {"code", "message", ...}}.
type arError struct {
	Status     int
	Code       string
	Message    string
	Route      string // "POST /v2/agents/x/runs": which call was refused, so a wrong address is easy to spot
	Retryable  bool
	RetryAfter time.Duration
	Details    map[string]any
}

func (e *arError) Error() string {
	text := fmt.Sprintf("AgentRun answered %d", e.Status)
	if e.Code != "" {
		text += " " + e.Code
	}
	if e.Message != "" {
		text += ": " + e.Message
	}
	if e.Route != "" {
		text += " (" + e.Route + ")"
	}
	return text
}

// transient is true when AgentRun said it cannot answer right now (HTTP 502,
// 503 or 504). Asking again a little later usually works.
func (e *arError) transient() bool {
	switch e.Status {
	case http.StatusBadGateway, http.StatusServiceUnavailable, http.StatusGatewayTimeout:
		return true
	}
	return false
}

// rateLimited is true when AgentRun asked us to slow down (HTTP 429).
func (e *arError) rateLimited() bool {
	return e.Status == http.StatusTooManyRequests || e.Code == "rate_limited"
}

// outOfMoney is true when AgentRun refused because the workspace has no credit
// left or has reached a spending cap (HTTP 402).
func (e *arError) outOfMoney() bool {
	return e.Status == http.StatusPaymentRequired || e.Code == "insufficient_credits" || e.Code == "spend_cap_reached"
}

// errorFrom reads an error answer. It copes with answers that are not the
// usual envelope (a proxy's HTML page, say) by keeping a short piece of text.
func errorFrom(resp *http.Response, body []byte) *arError {
	e := &arError{Status: resp.StatusCode}
	if resp.Request != nil && resp.Request.URL != nil {
		e.Route = resp.Request.Method + " " + resp.Request.URL.Path
	}
	var envelope struct {
		Error struct {
			Code         string         `json:"code"`
			Message      string         `json:"message"`
			Retryable    bool           `json:"retryable"`
			RetryAfterMS int64          `json:"retry_after_ms"`
			Details      map[string]any `json:"details"`
		} `json:"error"`
	}
	if json.Unmarshal(body, &envelope) == nil && envelope.Error.Code != "" {
		e.Code, e.Message = envelope.Error.Code, envelope.Error.Message
		e.Retryable, e.Details = envelope.Error.Retryable, envelope.Error.Details
		if envelope.Error.RetryAfterMS > 0 {
			e.RetryAfter = time.Duration(envelope.Error.RetryAfterMS) * time.Millisecond
		}
	} else {
		e.Message = shorten(strings.TrimSpace(string(body)), maxErrorBytes)
	}
	// The standard header wins over the body's figure when both are present.
	if d := parseRetryAfterHeader(resp.Header.Get("Retry-After"), time.Now()); d > 0 {
		e.RetryAfter = d
	}
	return e
}

func shorten(s string, n int) string {
	if len(s) > n {
		return s[:n] + "..."
	}
	return s
}

// call sends one JSON request and decodes the JSON answer into out (when out
// is not nil). It repeats the request after a pause while AgentRun answers
// "unavailable" (502, 503, 504; see retryPolicy), and nothing else: a rate
// limit must reach the caller at once so the next account can take over.
func (c *arClient) call(ctx context.Context, method, path string, headers map[string]string, in, out any) error {
	var data []byte
	if in != nil {
		var err error
		if data, err = json.Marshal(in); err != nil {
			return fmt.Errorf("encode request: %w", err)
		}
	}
	return c.withRetry(ctx, func() error { return c.callOnce(ctx, method, path, headers, data, out) })
}

// callOnce is one try of call.
func (c *arClient) callOnce(ctx context.Context, method, path string, headers map[string]string, data []byte, out any) error {
	var body io.Reader
	if data != nil {
		body = bytes.NewReader(data)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.base+path, body)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+c.key)
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "atrui")
	if data != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	for name, value := range headers {
		req.Header.Set(name, value)
	}

	resp, err := c.http.Do(req)
	if err != nil {
		return c.scrub(err)
	}
	defer resp.Body.Close()
	answer, err := io.ReadAll(io.LimitReader(resp.Body, maxJSONBytes))
	if err != nil {
		return c.scrub(err)
	}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return errorFrom(resp, answer)
	}
	if out == nil || len(bytes.TrimSpace(answer)) == 0 {
		return nil
	}
	if err := json.Unmarshal(answer, out); err != nil {
		return fmt.Errorf("AgentRun sent an answer that could not be read: %w", err)
	}
	return nil
}

// scrub makes sure a network error cannot carry the key into a log line.
func (c *arClient) scrub(err error) error {
	if c.key == "" || !strings.Contains(err.Error(), c.key) {
		return err
	}
	return errors.New(strings.ReplaceAll(err.Error(), c.key, "[key]"))
}

// idempotencyKey makes a fresh random key, so that sending the same create
// request twice can never start two runs.
func idempotencyKey() string {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return fmt.Sprintf("atrui-%d", time.Now().UnixNano())
	}
	return "atrui-" + hex.EncodeToString(b)
}

// ---------------------------------------------------------------------------
// Shapes of the answers. Only the fields Atrui uses are listed; AgentRun sends
// many more, and unknown fields are ignored.
// ---------------------------------------------------------------------------

// arTokens is the token usage AgentRun reports on a run's cost.
type arTokens struct {
	Input      int `json:"input"`
	Output     int `json:"output"`
	CacheRead  int `json:"cache_read"`
	CacheWrite int `json:"cache_write"`
	Requests   int `json:"requests"`
}

// arCost is what a run cost. USD is a pointer because AgentRun sends null for
// "not known yet", and that must never be mistaken for $0.
type arCost struct {
	USD         *float64  `json:"usd"`
	Basis       string    `json:"basis"`
	ChargeState *string   `json:"charge_state"`
	CapUSD      *float64  `json:"cap_usd"`
	Tokens      *arTokens `json:"tokens"`
	// BillableUSD is only read, to show it in the log when a charge does not
	// settle; it is not booked.
	BillableUSD *float64 `json:"billable_usd"`
}

// describe is the cost as AgentRun showed it, for a log line.
func (c arCost) describe() string {
	show := func(v *float64) string {
		if v == nil {
			return "null"
		}
		return fmt.Sprintf("%.6f", *v)
	}
	state := "null"
	if c.ChargeState != nil {
		state = *c.ChargeState
	}
	return fmt.Sprintf("usd=%s charge_state=%s billable_usd=%s cap_usd=%s", show(c.USD), state, show(c.BillableUSD), show(c.CapUSD))
}

// final says whether the cost can be booked as it stands. On the hosted
// service a run that has just ended shows its whole spending cap as "held";
// the real charge appears a short while later as "settled", or "released"
// when nothing is charged. Booking the held figure would count the full cap
// for every run. A service that sends no charge state (a local server) has
// a final figure as soon as it is not null.
func (c arCost) final() bool {
	if c.ChargeState != nil {
		switch *c.ChargeState {
		case "settled", "released":
			return true
		case "held":
			return false
		}
	}
	return c.USD != nil
}

// released is true when AgentRun says the run is not charged at all.
func (c arCost) released() bool {
	return c.ChargeState != nil && *c.ChargeState == "released"
}

type arRunError struct {
	Code      string         `json:"code"`
	Message   string         `json:"message"`
	Retryable bool           `json:"retryable"`
	Limit     string         `json:"limit"` // "usd" or "requests" for a spend cap
	Details   map[string]any `json:"details"`
	// NextAction is AgentRun's own advice for what to do about the failure. It
	// is kept as it came, to be shown to a person, never acted on.
	NextAction json.RawMessage `json:"next_action"`
}

// arPending says what a run that stopped to wait for a person is waiting for.
type arPending struct {
	Kind        string  `json:"kind"` // budget, question, approval, browser, computer, stopped
	Said        string  `json:"said"`
	Question    string  `json:"question"`
	Tool        string  `json:"tool"`
	ArgsPreview string  `json:"args_preview"`
	Instruction string  `json:"instruction"`
	CapUSD      float64 `json:"cap_usd"`
}

// arRun is one run, as read from POST /agents/{id}/runs or GET /runs/{id}.
type arRun struct {
	RunID       string `json:"run_id"`
	Status      string `json:"status"`
	PollAfterMS int    `json:"poll_after_ms"`
	Result      *struct {
		FinalAnswer *string `json:"final_answer"`
	} `json:"result"`
	Error   *arRunError `json:"error"`
	Cost    arCost      `json:"cost"`
	Pending *arPending  `json:"pending"`
}

// The statuses of a run.
const (
	runQueued        = "queued"
	runWorking       = "working"
	runInputRequired = "input_required"
	runPaused        = "paused"
	runCompleted     = "completed"
	runFailed        = "failed"
	runCancelled     = "cancelled"
)

func (r arRun) ended() bool {
	return r.Status == runCompleted || r.Status == runFailed || r.Status == runCancelled
}

// waitingForPerson is true while the run is parked until someone answers.
func (r arRun) waitingForPerson() bool {
	return r.Status == runInputRequired || r.Status == runPaused
}

// ---------------------------------------------------------------------------
// Routes
// ---------------------------------------------------------------------------

// agentDefinition is the part of an agent Atrui sets. Its fields are the ones
// both AgentRun's frozen hosted contract and its current server accept; Model
// is the exception, and is only sent when one was configured (see Execute).
type agentDefinition struct {
	ID           string   `json:"id"`
	Version      int      `json:"version"`
	Name         string   `json:"name"`
	Description  string   `json:"description,omitempty"`
	Instructions string   `json:"instructions"`
	Skills       []string `json:"skills"`
	Tools        []string `json:"tools"`
	Model        string   `json:"model,omitempty"`
}

// createAgent makes the agent and returns the id to start runs on. That is the
// id AgentRun answers with (agent_id), which is not guaranteed to be the one
// Atrui asked for: starting a run on a guessed id is what once ended in
// "404 not_found". Only when the answer carries no id is the asked-for one used.
//
// "It already exists" is success, because the asked-for id is derived from the
// whole definition and from the account's key, so an agent with that id is this
// account's own copy of the same one; its real id is then read back.
func (c *arClient) createAgent(ctx context.Context, def agentDefinition) (string, error) {
	body := map[string]any{"definition": def}
	headers := map[string]string{"Idempotency-Key": "atrui-agent-" + def.ID}
	var made struct {
		AgentID string `json:"agent_id"`
	}
	err := c.call(ctx, http.MethodPost, "/agents", headers, body, &made)
	var api *arError
	switch {
	case errors.As(err, &api) && api.Code == "agent_exists":
		return c.agentID(ctx, def.ID), nil
	case err != nil:
		return "", err
	case made.AgentID != "":
		return made.AgentID, nil
	}
	return def.ID, nil
}

// agentID reads back the id of an agent that already exists. It falls back to
// the asked-for id when the agent cannot be read, so a failure here shows up
// as the run's own clear error instead of a vague one.
func (c *arClient) agentID(ctx context.Context, asked string) string {
	var agent struct {
		AgentID string `json:"agent_id"`
	}
	if err := c.call(ctx, http.MethodGet, "/agents/"+url.PathEscape(asked), nil, nil, &agent); err != nil || agent.AgentID == "" {
		return asked
	}
	return agent.AgentID
}

// arLimits are the limits AgentRun says it enforces (GET /capabilities). A
// zero figure means "not stated".
type arLimits struct {
	MaxFilesPerRun  int `json:"max_files_per_run"`
	MaxMessageChars int `json:"max_message_chars"`
}

// defaultMaxFiles is what a run is allowed when AgentRun cannot be asked. The
// hosted service has answered "at most 20 files here", so this is the safe
// figure.
const defaultMaxFiles = 20

// readLimits asks AgentRun for its limits.
func (c *arClient) readLimits(ctx context.Context) (arLimits, error) {
	var caps struct {
		Limits arLimits `json:"limits"`
	}
	if err := c.call(ctx, http.MethodGet, "/capabilities", nil, nil, &caps); err != nil {
		return arLimits{}, err
	}
	return caps.Limits, nil
}

// runRequest is what starts a run.
type runRequest struct {
	Input      map[string]any `json:"input"`
	FileIDs    []string       `json:"file_ids,omitempty"`
	MaxCostUSD float64        `json:"max_cost_usd"`
}

func (c *arClient) createRun(ctx context.Context, agentID string, req runRequest, key string) (arRun, error) {
	var run arRun
	err := c.call(ctx, http.MethodPost, "/agents/"+url.PathEscape(agentID)+"/runs",
		map[string]string{"Idempotency-Key": key}, req, &run)
	return run, err
}

func (c *arClient) getRun(ctx context.Context, runID string) (arRun, error) {
	var run arRun
	err := c.call(ctx, http.MethodGet, "/runs/"+url.PathEscape(runID), nil, nil, &run)
	return run, err
}

func (c *arClient) cancelRun(ctx context.Context, runID string) error {
	return c.call(ctx, http.MethodPost, "/runs/"+url.PathEscape(runID)+"/cancel", nil, nil, nil)
}

// ---------------------------------------------------------------------------
// Files
// ---------------------------------------------------------------------------

// fileUpload is AgentRun's answer to "I want to send a file": the file's id
// and the place to send its bytes.
type fileUpload struct {
	File struct {
		FileID string `json:"file_id"`
	} `json:"file"`
	Upload struct {
		Method  string            `json:"method"`
		URL     string            `json:"url"`
		Headers map[string]string `json:"headers"`
	} `json:"upload"`
}

// uploadFile sends one file so that a run can read it, and returns its id.
// It is two steps: reserve the file (AgentRun says where to send the bytes),
// then send them.
func (c *arClient) uploadFile(ctx context.Context, path string, data []byte, sum string) (string, error) {
	var reserved fileUpload
	err := c.call(ctx, http.MethodPost, "/files", map[string]string{"Idempotency-Key": idempotencyKey()},
		map[string]any{"path": path, "size_bytes": len(data), "content_type": "text/plain", "sha256": sum}, &reserved)
	if err != nil {
		return "", err
	}
	if reserved.File.FileID == "" || reserved.Upload.URL == "" {
		return "", errors.New("AgentRun did not say where to send a file")
	}
	if err := c.sendBytes(ctx, reserved, data); err != nil {
		return "", err
	}
	return reserved.File.FileID, nil
}

// sendBytes puts a file's bytes at the address AgentRun named. The address may
// be on another host (a storage service), and the key is for AgentRun alone:
// it is sent only when the address is AgentRun's own.
func (c *arClient) sendBytes(ctx context.Context, up fileUpload, data []byte) error {
	return c.withRetry(ctx, func() error { return c.sendBytesOnce(ctx, up, data) })
}

// sendBytesOnce is one try of sendBytes. Sending the same bytes twice is
// harmless: AgentRun treats it as a repeat.
func (c *arClient) sendBytesOnce(ctx context.Context, up fileUpload, data []byte) error {
	base, err := url.Parse(c.base + "/")
	if err != nil {
		return err
	}
	target, err := base.Parse(up.Upload.URL)
	if err != nil {
		return fmt.Errorf("AgentRun gave an upload address that is not valid: %w", err)
	}
	if target.Scheme != "https" && target.Scheme != "http" {
		return fmt.Errorf("AgentRun gave an upload address that is not http(s): %q", target.Scheme)
	}
	// Only the two methods a file upload uses. Anything else would turn the
	// upload into a request of the caller's choosing against whatever host the
	// answer named.
	method := up.Upload.Method
	if method == "" {
		method = http.MethodPut
	}
	if method != http.MethodPut && method != http.MethodPost {
		return fmt.Errorf("AgentRun gave an upload method that is not PUT or POST: %q", method)
	}
	req, err := http.NewRequestWithContext(ctx, method, target.String(), bytes.NewReader(data))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/octet-stream")
	for name, value := range up.Upload.Headers {
		req.Header.Set(name, value)
	}
	if target.Scheme == base.Scheme && target.Host == base.Host {
		req.Header.Set("Authorization", "Bearer "+c.key)
	}
	resp, err := c.uploadClient(target).Do(req)
	if err != nil {
		return c.scrub(err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, maxErrorBytes))
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return errorFrom(resp, body)
	}
	return nil
}

// runFiles is the list of files a run holds. Complete is false until AgentRun
// has finished copying the run's files out of its machine.
type runFiles struct {
	Files []struct {
		Path      string `json:"path"`
		SizeBytes int64  `json:"size_bytes"`
	} `json:"files"`
	Complete  bool `json:"complete"`
	Truncated bool `json:"truncated"`
}

func (c *arClient) listRunFiles(ctx context.Context, runID string) (runFiles, error) {
	var list runFiles
	err := c.call(ctx, http.MethodGet, "/runs/"+url.PathEscape(runID)+"/files", nil, nil, &list)
	return list, err
}

// readRunFile fetches one file a run wrote. It refuses files bigger than max.
func (c *arClient) readRunFile(ctx context.Context, runID, path string, max int64) ([]byte, error) {
	segments := strings.Split(path, "/")
	for i, s := range segments {
		segments[i] = url.PathEscape(s)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet,
		c.base+"/runs/"+url.PathEscape(runID)+"/files/"+strings.Join(segments, "/"), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+c.key)
	req.Header.Set("Accept", "*/*")
	req.Header.Set("User-Agent", "atrui")
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, c.scrub(err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, max+1))
	if err != nil {
		return nil, c.scrub(err)
	}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return nil, errorFrom(resp, data)
	}
	if int64(len(data)) > max {
		return nil, fmt.Errorf("file %s is bigger than the %d bytes Atrui accepts", path, max)
	}
	return data, nil
}

// Charge is what AgentRun says a finished run cost.
type Charge struct {
	// Final is true once AgentRun has settled (or released) the charge. Until
	// then USD means nothing.
	Final bool
	// USD is the real cost: zero for a released charge.
	USD float64
	// Seen is how AgentRun showed the charge, for the log.
	Seen string
}

// CheckCharge asks AgentRun what a finished run cost. The hosted service shows
// a held charge for a while after a run ends, so a caller keeps asking until
// Final is true. endpoint and key are the account's own.
func CheckCharge(ctx context.Context, endpoint, key, runID string) (Charge, error) {
	client, err := newARClient(&http.Client{Timeout: 30 * time.Second}, endpoint, key)
	if err != nil {
		return Charge{}, err
	}
	run, err := client.getRun(ctx, runID)
	if err != nil {
		return Charge{}, err
	}
	charge := Charge{Seen: run.Cost.describe()}
	switch {
	case run.Cost.released():
		charge.Final = true
	case run.Cost.USD != nil && run.Cost.final():
		charge.Final, charge.USD = true, *run.Cost.USD
	}
	return charge, nil
}
