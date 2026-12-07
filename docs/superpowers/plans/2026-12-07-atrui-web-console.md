# Atrui Console Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use `superpowers:subagent-driven-development` (recommended) or `superpowers:executing-plans` to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Replace the read-only dashboard on `:28784` with a complete remote control for Atrui — a web app where one person can log in with a code, watch the swarm, talk to the orchestrator, answer what needs a person, start and steer goals, read diffs, and ship — from a laptop or a phone, against a machine that is not in front of them.

**Architecture:** The Go daemon already owns every capability: `internal/chat` decides what a typed line means, `fleet.converse`/`fleet.steer`/`fleet.answerCommand` carry it out, `fleet.Status` builds the whole picture. This plan adds two things and subtracts one. It adds a `web.Controller` boundary so those actions can be called over HTTP with the same permission checks as the existing `POST /api/goals`, and a passcode gate so the app is safe to reach remotely. It subtracts the current single 1282-line page in favour of embedded static modules — still no bundler, no npm, no client dependencies. The page becomes an app shell: a goals rail, a live feed, an inspector, and a prompt bar that is the same conversation the terminal has.

**Tech Stack:** Go 1.24 (stdlib `net/http`, `crypto/hmac`, `embed`, `encoding/json`), plain ES2022 modules served from the binary, `text/template`-free hyperscript DOM helpers, SSE for streaming, `Inter` + `JetBrains Mono` (already embedded).

**Spec:** `BRAND_KIT.md` (Obsidian Forge: tokens, type, shape, voice, credit line) and `internal/web/interface.go` (the `Status` contract). Both travel with this plan; every task's requirements include both.

---

## What "everything" means

The bar for this build. Each row is a capability, and a task below owns it.

| Capability | Today | After |
| --- | --- | --- |
| Watch the swarm | poll every 2s | live stream, sub-second |
| Ask the orchestrator a question | terminal only | prompt bar, answered by `internal/chat` |
| Answer a goal that needs a person | terminal only | a card with the reason and numbered choices |
| Start a goal | yes | yes, with `@project` targeting |
| Pause / resume / retry / skip / cancel | terminal only | controls on the goal and on each stuck task |
| Read a diff | read-only drawer | inspector with per-file folding |
| Ship / roll back | two-tap buttons | unchanged behaviour, better placement |
| Switch project | terminal only | header switcher, keyboard cycling |
| Change a daily budget | terminal only | settings sheet |
| Read raw error text | `Ctrl+D` | Details disclosure, never in a primary view |
| Recover from failing baseline tests | terminal only | two-choice card |
| Reach it from a phone | no | yes, code login, responsive to 320px |

## Global Constraints

- `CGO_ENABLED=0`; must cross-compile to `linux/amd64`, `darwin/arm64`, `windows/amd64`.
- `gofmt -w .`, `go vet ./...`, `CGO_ENABLED=0 go test -race ./...` clean before every commit.
- No new Go module dependencies. No npm, no bundler, no client framework, no CDN.
- Every asset is embedded with `go:embed` and served from the binary. The app works with no network beyond the daemon.
- Only Obsidian Forge tokens (`BRAND_KIT.md`). No gradients, glows, drop shadows, pure black or pure white. No new colours.
- State is never carried by colour alone; every state gets a symbol or a word.
- Every control: visible 2px `--amber` focus ring, offset 2px; ≥44px hit target on coarse pointers.
- Body text 4.5:1 minimum. `--dim` is the floor for text.
- `prefers-reduced-motion: reduce` disables every transition and the spinner animation.
- No emoji anywhere in UI copy, code or commits.
- Every mutating request is `POST`, `Content-Type: application/json`, and passes the existing `sameOriginJSON` check.
- Conventional Commits, subject ≤ 72 chars. Branch `feat/<slug>`; never commit to `main`.
- The credit line from `BRAND_KIT.md` appears in the app footer, in those words.

## Review Focus

The five inputs most likely to bite a real person, which no task's happy-path test covers unless the plan says so. Each is pinned by a test in the task named.

1. **A half-typed goal when the stream drops.** The connection dies mid-sentence; the person keeps typing, goes offline for two minutes, comes back. A composer that is re-rendered from the stream will empty itself and lose their work. Expectation: typed text survives every reconnect, and is only cleared by a successful send. → pinned in Task 15.
2. **A code typed wrong six times.** The passcode is 6 digits: one million combinations. Without throttling that is a few hours of automated guessing. Expectation: the sixth wrong attempt locks that address out, the lock is visible and says how long is left, and a correct code during a lock is still refused. → pinned in Task 3.
3. **Two people acting on the same goal at once.** The owner taps "retry" on their laptop while a collaborator taps "skip" on a phone. Expectation: the second action is refused with a plain sentence, not silently applied to a goal that has moved on. → pinned in Task 6.
4. **A goal that needs a person, on a 320px screen.** The reason is three sentences of technical English and the three choices are below the fold of a fixed-height card. Expectation: the choices are always visible without scrolling, and the reason is what gets truncated, never the controls. → pinned in Task 18.
5. **A daemon that restarts while the tab is open.** Every session cookie outlives it, every stream 404s, and the cached `Status` is a lie. Expectation: the app shows one calm "Reconnecting" state, keeps the last picture rather than blanking, and resumes without a reload. → pinned in Task 11.

---

## File Structure

**Created — Go**

| File | Responsibility |
| --- | --- |
| `internal/web/impl_login.go` | passcode storage, sessions, attempt throttling, the login and logout endpoints |
| `internal/web/impl_control.go` | `POST` handlers for answer, steer, say, recover, budget, project |
| `internal/web/impl_stream.go` | `GET /api/stream`, the whole-status SSE stream |
| `internal/web/impl_static.go` | `go:embed` of `static/`, content types, `ETag`, immutable caching |
| `cmd/atrui/fleet_control.go` | `fleet` implements `web.Controller`, delegating to `converse`/`steer`/`answerCommand`/`recoverCommand` |
| `cmd/atrui/passcode.go` | `atrui passcode` — show, rotate, and set the code |
| `cmd/atrui/cmd_demo.go` | `atrui demo` — serve the real app against fixed sample data, for design work and screenshots |

**Created — client (all embedded)**

| File | Responsibility |
| --- | --- |
| `internal/web/static/tokens.css` | the brand kit as custom properties, plus resets |
| `internal/web/static/app.css` | primitives: panel, pill, button, field, rail, scroll area |
| `internal/web/static/dom.js` | `h()`, `mount()`, `paint()`, focus preservation, `escape` |
| `internal/web/static/format.js` | `money`, `ago`, `clock`, `plural`, `titleCase` |
| `internal/web/static/api.js` | `get`, `post`, `stream`, one error shape, reconnect |
| `internal/web/static/store.js` | state, `reduce`, subscriptions, optimistic actions |
| `internal/web/static/app.js` | bootstrap, hash router, shell render |
| `internal/web/static/views/goals.js` | rail: goals, waves, tasks |
| `internal/web/static/views/feed.js` | the live feed, cost collapsing |
| `internal/web/static/views/needs.js` | the needs-you card |
| `internal/web/static/views/composer.js` | prompt bar and conversation thread |
| `internal/web/static/views/diff.js` | the inspector |
| `internal/web/static/views/swarm.js` | agent theater and topology |
| `internal/web/static/views/spend.js` | budget, providers, KPIs |
| `internal/web/static/views/login.js` | the code screen |

**Modified**

| File | Change |
| --- | --- |
| `internal/web/interface.go` | add `Controller`, `SayResult`, `Passcode`, `StatusFeed`; add three fields to `Options` |
| `internal/web/impl_server.go` | register the new routes |
| `internal/web/impl_access.go` | let a session carry owner-level rights as well as an invite |
| `internal/web/index.html` | reduced to a shell that loads the modules |
| `cmd/atrui/fleet_serve.go` | pass `Controller`, `Passcode`, `Stream` into `Options` |
| `cmd/atrui/main.go` | register `passcode` and `demo` subcommands |
| `CLAUDE.md` | record the new surface |

---

# Phase A — Getting in

## Task 1: The passcode

**Files:**
- Create: `internal/web/impl_login.go`
- Test: `internal/web/web_login_test.go`

**Interfaces:**
- Produces: `type Passcode struct{...}`, `func NewPasscode(dir string) (*Passcode, error)`, `func (p *Passcode) Code() string`, `func (p *Passcode) Rotate() (string, error)`, `func (p *Passcode) Check(code string) bool`, `func (p *Passcode) Off() bool`
- Consumes: nothing.

`Passcode` keeps a six-digit code in `<dir>/passcode` with mode `0600`. A code is generated on first open when the file is missing. `Check` uses `crypto/subtle.ConstantTimeCompare` on the normalized code. `Off()` is true when the file contains the literal `off`, which disables the gate for someone who only ever uses the machine locally.

- [ ] **Step 1: Write the failing tests**

```go
func TestPasscodeGeneratesSixDigitsOnFirstOpen(t *testing.T)
func TestPasscodeCheckAcceptsOnlyTheStoredCode(t *testing.T)
func TestPasscodeRotateReplacesTheCodeAndTheOldOneStopsWorking(t *testing.T)
func TestPasscodeOffDisablesTheGate(t *testing.T)
func TestPasscodeRejectsNonSixDigitCodesAndKeepsTheFilePrivate(t *testing.T)
```

The last test asserts the file mode is `0600` and that `Check("12345")`, `Check("1234567")` and `Check("abcdef")` are all false without error.

- [ ] **Step 2: Run to verify they fail**

Run: `CGO_ENABLED=0 go test ./internal/web -run Passcode -v`
Expected: FAIL, `undefined: NewPasscode`

- [ ] **Step 3: Implement `NewPasscode`, `Code`, `Rotate`, `Check`, `Off`**

Generate with `crypto/rand` over `0..999999`, formatted `%06d`. Store as one line. Trim spaces and any leading `code:` so a person pasting from a message still works.

- [ ] **Step 4: Run the tests**

Run: `CGO_ENABLED=0 go test ./internal/web -run Passcode -v`
Expected: PASS

- [ ] **Step 5: Commit**

```bash
git add internal/web/impl_login.go internal/web/web_login_test.go
git commit -m "feat(web): store a six-digit passcode for the dashboard"
```

## Task 2: Sessions

**Files:**
- Modify: `internal/web/impl_login.go`
- Modify: `internal/web/impl_access.go`
- Test: `internal/web/web_login_test.go`

**Interfaces:**
- Produces: `func (p *Passcode) NewSession(now time.Time) (token string, expiry time.Time, err error)`, `func (p *Passcode) Session(token string, now time.Time) bool`, and `POST /api/login`, `POST /api/logout`
- Consumes: `Passcode` from Task 1.

A session is a random 32-byte token in an `HttpOnly`, `SameSite=Strict`, `Path=/` cookie named `atrui_session`, plus an HMAC-SHA256 over `token|expiry` keyed by a `session.key` file in the same directory. Stateless, so it survives a daemon restart. 30-day expiry.

`guard` gains one branch: a valid session yields `roleOwner`. The existing rule — loopback is owner, invite tokens for everyone else — is untouched. A request with forwarding headers is still never trusted as local.

- [ ] **Step 1: Write the failing tests**

```go
func TestLoginSetsAnHttpOnlyStrictCookieAndGrantsOwner(t *testing.T)
func TestLoginWithTheWrongCodeSetsNoCookie(t *testing.T)
func TestSessionSurvivesANewPasscodeValueButNotExpiry(t *testing.T)
func TestGuardTreatsAValidSessionAsOwnerEvenWhenProxied(t *testing.T)
func TestGuardStillRefusesAnInviteViewerForOwnerOnlyActions(t *testing.T)
```

- [ ] **Step 2: Run to verify they fail**

Run: `CGO_ENABLED=0 go test ./internal/web -run Session -v`
Expected: FAIL

- [ ] **Step 3: Implement the session token, the cookie, and the `guard` branch**

`Session` compares with `hmac.Equal`. Expiry is recomputed from the signed payload, never from the cookie's own attributes.

- [ ] **Step 4: Run the tests**

Run: `CGO_ENABLED=0 go test ./internal/web -run 'Session|Login|Guard' -v`
Expected: PASS

- [ ] **Step 5: Commit**

```bash
git commit -m "feat(web): let a signed session cookie sign a person in"
```

## Task 3: Throttling

**Files:**
- Modify: `internal/web/impl_login.go`
- Test: `internal/web/web_login_test.go`

**Interfaces:**
- Produces: `type attempts struct{...}`, `func newAttempts(now func() time.Time) *attempts`, `func (a *attempts) Allow(ip string) (ok bool, wait time.Duration)`, `func (a *attempts) Fail(ip string)`, `func (a *attempts) Clear(ip string)`
- Consumes: nothing.

Six digits is one million combinations, so the gate is only as good as the limit on guesses. Five failures from one address locks it for 60 seconds, doubling each further failure to a 1-hour ceiling. `Allow` is consulted before `Check`, so a correct code during a lock is still refused — that is Review Focus 2.

- [ ] **Step 1: Write the failing tests**

```go
func TestFiveWrongCodesLockTheAddress(t *testing.T)
func TestACorrectCodeDuringALockIsRefused(t *testing.T)
func TestTheLockClearsAndSaysHowLongIsLeft(t *testing.T)
func TestOneAddressLockingDoesNotLockAnother(t *testing.T)
```

- [ ] **Step 2: Run to verify they fail.** Expected: FAIL

- [ ] **Step 3: Implement `attempts`**

Keep a map keyed by address, each entry holding failures and a `lockedUntil`. Guard the map with a mutex: `Status` calls arrive concurrently.

- [ ] **Step 4: Run the tests.** Expected: PASS

- [ ] **Step 5: Commit**

```bash
git commit -m "feat(web): throttle passcode guesses so six digits is enough"
```

## Task 4: `atrui passcode`

**Files:**
- Create: `cmd/atrui/passcode.go`
- Modify: `cmd/atrui/main.go`
- Test: `cmd/atrui/passcode_test.go`

**Interfaces:**
- Produces: `func runPasscode(args []string, stdout, stderr io.Writer) error`
- Consumes: `web.NewPasscode` from Task 1.

`atrui passcode` prints the current code and the URL to type it at. `atrui passcode new` rotates and prints the new one. `atrui passcode off` disables the gate; `atrui passcode on` re-enables it with a fresh code.

- [ ] **Step 1: Write the failing tests**

```go
func TestPasscodeCommandPrintsTheCode(t *testing.T)
func TestPasscodeNewRotatesAndPrintsSomethingNew(t *testing.T)
func TestPasscodeOffAndOn(t *testing.T)
func TestPasscodeRejectsAnUnknownAction(t *testing.T)
```

- [ ] **Step 2: Run to verify they fail.** Expected: FAIL

- [ ] **Step 3: Implement `runPasscode` and register it in `main.go`**

- [ ] **Step 4: Run the tests.** Expected: PASS

- [ ] **Step 5: Commit**

```bash
git commit -m "feat(cli): add atrui passcode to show and rotate the login code"
```

---

# Phase B — The control API

## Task 5: The `Controller` boundary

**Files:**
- Modify: `internal/web/interface.go`
- Test: `internal/web/web_control_test.go`

**Interfaces:**
- Produces:

```go
type Controller interface {
	Say(ctx context.Context, project, text, by string) (SayResult, error)
	Answer(ctx context.Context, goalID, choice, by string) (string, error)
	Steer(ctx context.Context, project, action, task, by string) (string, error)
	Recover(ctx context.Context, goalID, choice, by string) (string, error)
}

type SayResult struct {
	Answer  string `json:"answer"`
	GoalID  string `json:"goal_id,omitempty"`
	Handled bool   `json:"handled"`
}
```

Also added here, because later tasks code against it and must not re-declare it:

```go
type StatusFeed interface {
	Watch() (<-chan struct{}, func())
}
```

- `Options` gains `Controller Controller`, `Passcode *Passcode`, `Stream StatusFeed`.

- [ ] **Step 1: Write the failing test** — a request to each new route with no `Controller` in `Options` returns `501` with a JSON `error`, and each with a `Controller` returns what it produced.

- [ ] **Step 2: Run to verify it fails.** Expected: FAIL

- [ ] **Step 3: Add the types and the three `Options` fields.** No routes yet; this task only fixes the shape so Phase C's implementers code against it.

- [ ] **Step 4: Run.** Expected: PASS

- [ ] **Step 5: Commit**

```bash
git commit -m "feat(web): define the controller boundary the app will call"
```

## Task 6: Answer a goal that needs a person

**Files:**
- Create: `internal/web/impl_control.go`
- Modify: `internal/web/impl_server.go`
- Test: `internal/web/web_control_test.go`

**Interfaces:**
- Produces: `POST /api/goals/{id}/answer` taking `{"choice":"retry"|"skip"|"cancel"}` and returning `{"message":"…"}`
- Consumes: `Controller.Answer`.

Every handler in this file follows the shape `submitGoal` already uses: `nil` controller → `501`, not `canSubmit` → `403`, not `sameOriginJSON` → `403`, bad body → `400`, error → `422` with the error's text, success → `200`. Extract that preamble into `func guardAction(w http.ResponseWriter, r *http.Request, has bool) (ok bool)` and use it in every handler here.

A goal that has already moved on — of the five answers, three name it — returns `409` with "that goal has already moved on; look at what it is doing now". That is Review Focus 3.

- [ ] **Step 1: Write the failing tests**

```go
func TestAnswerRejectsViewerAndCrossOrigin(t *testing.T)
func TestAnswerPassesTheChoiceThroughToTheController(t *testing.T)
func TestAnswerRejectsAnUnknownChoice(t *testing.T)
func TestAnswerSaysSoWhenTheGoalHasMovedOn(t *testing.T)
```

- [ ] **Step 2: Run to verify they fail.** Expected: FAIL

- [ ] **Step 3: Implement the handler, the shared preamble and the route**

Validate `choice` against a set before calling through.

- [ ] **Step 4: Run the tests.** Expected: PASS

- [ ] **Step 5: Commit**

```bash
git commit -m "feat(web): answer a goal that is waiting on a person"
```

## Task 7: Steer

**Files:**
- Modify: `internal/web/impl_control.go`
- Modify: `internal/web/impl_server.go`
- Test: `internal/web/web_control_test.go`

**Interfaces:**
- Produces: `POST /api/goals/{id}/steer` taking `{"action":"pause"|"resume"|"retry"|"skip"|"cancel","task":"t-id"}` and returning `{"message":"…"}`
- Consumes: `Controller.Steer`.

- [ ] **Step 1: Write the failing tests**

```go
func TestSteerAcceptsTheFiveActions(t *testing.T)
func TestSteerRejectsAnUnknownAction(t *testing.T)
func TestSteerPassesTheTaskAlong(t *testing.T)
func TestSteerRejectsViewerAndCrossOrigin(t *testing.T)
```

- [ ] **Step 2: Run to verify they fail.** Expected: FAIL

- [ ] **Step 3: Implement.** Widen the action set from Task 6's selection; `task` is optional and passed through unchanged.

- [ ] **Step 4: Run.** Expected: PASS

- [ ] **Step 5: Commit**

```bash
git commit -m "feat(web): pause, resume, retry, skip and cancel from the app"
```

## Task 8: Say

**Files:**
- Modify: `internal/web/impl_control.go`
- Modify: `internal/web/impl_server.go`
- Test: `internal/web/web_control_test.go`

**Interfaces:**
- Produces: `POST /api/say` taking `{"text":"…","project":"remy"}` and returning a `SayResult`
- Consumes: `Controller.Say`.

This is the prompt bar. The answer is the orchestrator's reply, verbatim, because `internal/chat` already writes it for a person. `goal_id` is filled when a goal actually started. Bound `text` at `maxGoalBytes`.

- [ ] **Step 1: Write the failing tests**

```go
func TestSayReturnsTheOrchestratorAnswer(t *testing.T)
func TestSayReportsTheGoalItStarted(t *testing.T)
func TestSayRejectsEmptyAndOversizeText(t *testing.T)
```

- [ ] **Step 2: Run to verify they fail.** Expected: FAIL

- [ ] **Step 3: Implement.** Trim, reject empty, reject over-long, pass `byLine(r.Context())` as the author.

- [ ] **Step 4: Run.** Expected: PASS

- [ ] **Step 5: Commit**

```bash
git commit -m "feat(web): talk to the orchestrator from the prompt bar"
```

## Task 9: Recovery, budget and project

**Files:**
- Modify: `internal/web/impl_control.go`
- Modify: `internal/web/impl_server.go`
- Test: `internal/web/web_control_test.go`

**Interfaces:**
- Produces: `POST /api/goals/{id}/recover` taking `{"choice":"fix"|"build"}`; `POST /api/budget` taking `{"project":"remy","usd":18.0}`; `POST /api/projects/select` taking `{"project":"remy"}`
- Consumes: `Controller.Recover`; the fleet already exposes the budget and project selection to the terminal, and this task adds them to `Controller` as `SetBudget(ctx, project string, usd float64, by string) (string, error)` and nothing for select — selection is client state, so it is stored in the URL and the store, not the daemon.

- [ ] **Step 1: Write the failing tests**

```go
func TestRecoverTakesTheTwoChoices(t *testing.T)
func TestBudgetRejectsNegativeAndNonNumeric(t *testing.T)
func TestBudgetPassesTheValueThrough(t *testing.T)
```

- [ ] **Step 2: Run to verify they fail.** Expected: FAIL

- [ ] **Step 3: Implement.** Add `SetBudget` to `Controller` in `interface.go` alongside `Recover`.

- [ ] **Step 4: Run.** Expected: PASS

- [ ] **Step 5: Commit**

```bash
git commit -m "feat(web): offer the two ways out of a failing baseline, and the budget"
```

## Task 10: The fleet implements the controller

**Files:**
- Create: `cmd/atrui/fleet_control.go`
- Modify: `cmd/atrui/fleet_serve.go`
- Test: `cmd/atrui/fleet_control_test.go`

**Interfaces:**
- Produces: `func (f *fleet) Say(...)`, `func (f *fleet) Answer(...)`, `func (f *fleet) Steer(...)`, `func (f *fleet) Recover(...)`, `func (f *fleet) SetBudget(...)` — all satisfying `web.Controller`.
- Consumes: `f.converse` (`cmd/atrui/chat.go:49`), `f.steer`, `f.answerCommand` (`cmd/atrui/needs_answer.go`), `f.recoverCommand`, `f.budget`.

`Say` reuses `f.say`'s logic but must report whether a goal started, which `f.say` currently swallows. Refactor: extract `func (f *fleet) sayOutcome(ctx, text) (chatOutcome, error)` from `f.say`, have `f.say` call it, and have `Say` call it too. One behaviour, two callers.

`Answer` maps the three choices onto the arguments `answerCommand` already parses, then returns its message.

- [ ] **Step 1: Write the failing tests**

```go
func TestSayReportsNoGoalForAQuestion(t *testing.T)
func TestSayStartsAGoalForARequest(t *testing.T)
func TestAnswerRetrySkipCancelReachTheBoard(t *testing.T)
func TestSteerPauseStopsNewWork(t *testing.T)
```

Use the existing `newTestFleet` helper pattern from `cmd/atrui/fleet_commands_test.go`.

- [ ] **Step 2: Run to verify they fail.** Expected: FAIL

- [ ] **Step 3: Implement the five methods and the `sayOutcome` extraction**

- [ ] **Step 4: Run.** Expected: PASS

- [ ] **Step 5: Wire into `fleet_serve.go`**

```go
dashboard.Controller = f
dashboard.Passcode = passcode
dashboard.Stream = f.stream
```

- [ ] **Step 6: Run everything**

Run: `gofmt -w . && go vet ./... && CGO_ENABLED=0 go test -race ./...`

- [ ] **Step 7: Commit**

```bash
git commit -m "feat(daemon): hand the app the same actions the terminal has"
```

---

# Phase C — Live

## Task 11: One stream for the whole picture

**Files:**
- Create: `internal/web/impl_stream.go`
- Modify: `internal/web/interface.go`
- Test: `internal/web/web_stream_test.go`

**Interfaces:**
- Produces: `GET /api/stream` → `text/event-stream` of `data: <Status JSON>\n\n`
- Consumes: `StatusFeed` and `SwarmFeed.Watch()`, both already declared; `SwarmFeed.Watch()` fires whenever anything changes.

Send one frame immediately, then one per change signal, coalesced to at most one frame per 250ms, with a `: keep-alive` comment every 20s so a proxy does not close an idle connection.

Review Focus 5: when the daemon restarts, the client's `EventSource` retries by itself — the page must not clear state on `error`. The task's test asserts the server sends a full frame first, never a delta, so a reconnect is always self-healing.

- [ ] **Step 1: Write the failing tests**

```go
func TestStreamSendsAFullFrameFirst(t *testing.T)
func TestStreamSendsOneFramePerChangeSignal(t *testing.T)
func TestStreamCoalescesBursts(t *testing.T)
func TestStreamIgnoresAWriteAfterTheClientLeaves(t *testing.T)
```

- [ ] **Step 2: Run to verify they fail.** Expected: FAIL

- [ ] **Step 3: Implement the handler and the route**

Reuse `serveSwarm`'s structure (`internal/web/impl_swarm.go`) for headers, flushing and shutdown. Always check `ctx.Done()` and the stop channel.

- [ ] **Step 4: Run.** Expected: PASS

- [ ] **Step 5: Commit**

```bash
git commit -m "feat(web): stream the whole status instead of polling for it"
```

---

# Phase D — The app

The design bar for Phase D and E, applied to every view:

- **One canvas, one raised surface.** `--obsidian` page, `--panel` cards, 1px `--hairline`. Hierarchy from size, weight and space only.
- **One accent.** Amber means selected, focused, in progress, or the one primary button. Emerald, cyan and crimson only carry state and always sit next to a symbol or a word.
- **Single viewport.** The shell is `100dvh` with three regions that scroll independently. The page itself never scrolls on desktop.
- **The feed is the product.** Not a table, not a log. One line per event, newest first, with the time and cost pushed to the right edge, and money-only rows collapsed.
- **Disclosure, not dumping.** Raw error text, diffs and traces live behind "Details". A primary view never shows a stack trace.
- **The composer never loses a keystroke.** It is not re-rendered by the stream.

## Task 12: Static assets in the binary

**Files:**
- Create: `internal/web/static/*` (empty placeholders for now), `internal/web/impl_static.go`
- Modify: `internal/web/impl_server.go`, `internal/web/impl_server.go`'s `serveIndex`
- Test: `internal/web/web_test.go`

**Interfaces:**
- Produces: `GET /static/{path...}` served from `embed.FS`; `index.html` reduced to the shell
- Consumes: nothing.

`go:embed static` into an `fs.FS`. Correct `Content-Type` per extension, `Cache-Control: public, max-age=31536000, immutable` for hashed names and `no-cache` for `index.html`. An `ETag` from the file's mod-across-builds hash. Path traversal is refused by `fs.ValidPath` before `ServeContent`.

- [ ] **Step 1: Write the failing tests** — a known file serves with the right type; `../../etc/passwd` is refused; `index.html` is `no-cache`.
- [ ] **Step 2: Run to verify they fail.** Expected: FAIL
- [ ] **Step 3: Implement.** Keep the existing `serveFont` working.
- [ ] **Step 4: Run.** Expected: PASS
- [ ] **Step 5: Commit**

```bash
git commit -m "feat(web): serve the app from embedded modules"
```

## Task 13: Tokens and primitives

**Files:**
- Create: `internal/web/static/tokens.css`, `internal/web/static/app.css`
- Test: `internal/web/web_test.go` (assert both are embedded and non-empty)

**Interfaces:**
- Produces: CSS custom properties exactly as `BRAND_KIT.md` lists them; classes `.panel`, `.pill`, `.pill--ok|warn|bad|live`, `.btn`, `.btn--primary`, `.btn--danger`, `.field`, `.rail`, `.scroll`, `.hairline`, `.muted`, `.dim`, `.num`

- [ ] **Step 1: Write the failing test** — both files are in the embedded FS and contain `--obsidian: #09090B` and `--amber: #F59E0B`.
- [ ] **Step 2: Run to verify it fails.** Expected: FAIL
- [ ] **Step 3: Write the CSS.** Include `:focus-visible`, `@media (prefers-reduced-motion: reduce)`, `@media (pointer: coarse)`, and `font-variant-numeric: tabular-nums` scoped to `.num` rather than globally.
- [ ] **Step 4: Run.** Expected: PASS
- [ ] **Step 5: Commit**

```bash
git commit -m "feat(web): add the Obsidian Forge tokens and primitives"
```

## Task 14: The shell

**Files:**
- Create: `internal/web/static/app.js`, `internal/web/static/dom.js`, `internal/web/index.html`
- Test: manual via `atrui demo` (Task 26) plus `internal/web/web_test.go` asserting the shell markup exists

**Interfaces:**
- Produces: `h(tag, attrs, ...children)`, `mount(el, node)`, `preserveFocus(fn)`, and a hash router with `#/`, `#/swarm`, `#/spend`, `#/settings`

Three regions, `100dvh`, no page scroll:

```
┌─ header: ◈ Atrui · <project ▾> · state pill · $x of $y · people ─┐
├──────────────┬───────────────────────────────┬──────────────────┤
│ rail         │ main                          │ inspector        │
│ goals        │ needs-you card, then feed     │ diff / details   │
│ + tasks      │                               │ or nothing       │
├──────────────┴───────────────────────────────┴──────────────────┤
│ composer / conversation                                          │
├──────────────────────────────────────────────────────────────────┤
│ credit line                                                      │
└──────────────────────────────────────────────────────────────────┘
```

Rail 300px, inspector 420px, both collapsible; below 900px they become overlay sheets and the composer is the only persistent chrome.

- [ ] **Step 1: Write the shell and the router** with empty view stubs.
- [ ] **Step 2: Verify by eye** with `atrui demo` at 1440x900, 1024x768 and 375x812. Capture a screenshot at each. Expected: three regions, no page scrollbar on desktop, the credit line visible.
- [ ] **Step 3: Commit**

```bash
git commit -m "feat(web): lay out the app as a shell with three regions"
```

## Task 15: Store, transport and connection state

**Files:**
- Create: `internal/web/static/store.js`, `internal/web/static/api.js`
- Test: manual + a Node-free assertion is not possible, so this task's proof is the demo screenshot and the behaviours listed

**Interfaces:**
- Produces: `store.state`, `store.subscribe(fn)`, `store.set(patch)`, `api.say(text, project)`, `api.answer(goal, choice)`, `api.steer(goal, action, task)`, `api.stream(onStatus, onState)`

`onState` is one of `live`, `reconnecting`, `offline`. On `reconnecting`, the header pill turns amber with "Reconnecting" and the last picture stays. Never blank the page.

Review Focus 1: the composer's draft text lives in `store.state.draft`, is written on every `input` event, and is only cleared after a successful send. A stream frame must not touch `draft`.

- [ ] **Step 1: Implement `api.stream`** over `EventSource` with an explicit `close()` on view teardown, and exponential backoff capped at 10s.
- [ ] **Step 2: Verify Review Focus 1 by hand** — type half a sentence, stop the demo server, restart it, confirm the text is still there and the composer never re-rendered.
- [ ] **Step 3: Commit**

```bash
git commit -m "feat(web): keep a live stream and never lose a typed draft"
```

---

# Phase E — The views

## Task 16: Goals rail

**Files:** Create `internal/web/static/views/goals.js`

**Interfaces:** Consumes `store.state.status.threads`, `store.state.selectedProject`.
Produces `<ol class="rail__goals">`; each goal a button, each expanded goal a task list.

Each row: state glyph and word, title, one progress line. The progress line is what the terminal shows and may be long: it clamps to two lines and never pushes the row to a third. Stuck tasks show their `note` only when the goal is expanded.

- [ ] **Step 1:** Render from real data in the demo.
- [ ] **Step 2:** Verify: every goal in the sample data appears; the selected goal is amber and carries `aria-expanded`; keyboard `↑`/`↓` moves selection.
- [ ] **Step 3:** Commit `feat(web): show the goals and their tasks in the rail`.

## Task 17: The feed

**Files:** Create `internal/web/static/views/feed.js`

**Interfaces:** Consumes `store.state.status.activity`.

Port `collapseCosts` and `collapseAttempts` from `internal/tui/impl_timeline.go` to JS in one function `collapseActivity(activity)` returning rows with `{kind, text, at, cost, costOnly, repeats}`. A task that was built and retried four times must appear once, with a count.

- [ ] **Step 1:** Implement `collapseActivity` with the same semantics as the Go version.
- [ ] **Step 2:** Verify against a fixture that reproduces the real problem: three tasks, each `Building` then `Hit a snag` four times, interleaved with money rows. Expected: seven rows, not twenty-three, and one row reads `… · 4 tries`.
- [ ] **Step 3:** Commit `feat(web): fold retries and costs so the feed reads like a story`.

## Task 18: The needs-you card

**Files:** Create `internal/web/static/views/needs.js`

**Interfaces:** Consumes `thread.needsYou`, `thread.checks`, `task.note`. Produces calls to `api.answer(goal, choice)`.

The centrepiece; it is the thing the terminal got wrong for a week. Above the feed, amber left rule, and it contains, in this order: the goal title, `Only you can check:` and the checklist, the reason, then the three choices as real buttons with visible keys `1`/`2`/`3`, then "or type an answer below".

Review Focus 4: the card has a fixed max height; the **reason** is the part that truncates with an ellipsis and a "Read the whole reason" disclosure. The three buttons are pinned to the bottom of the card and are always visible at 320px.

- [ ] **Step 1:** Implement the card.
- [ ] **Step 2:** Verify at 375px: all three buttons visible without scrolling; the reason truncates.
- [ ] **Step 3:** Verify pressing `1` calls the API and the card is replaced by the reply.
- [ ] **Step 4:** Commit `feat(web): say what a goal needs and let it be answered`.

## Task 19: Composer and conversation

**Files:** Create `internal/web/static/views/composer.js`

**Interfaces:** Consumes `api.say`, `store.state.draft`, `store.state.conversation`.

The prompt bar submits one line; the answer appears as a turn above it, with the person's line right-aligned on `--panel` and the orchestrator's left-aligned on `--obsidian` with a `◈` marker. A started goal shows as a quiet line: `Planning “Add the retry”. Watch it in the rail.`

Enter sends, Shift+Enter breaks the line. `/` opens a command list (goal, budget, share, projects). `@` completes a file from the selected project.

- [ ] **Step 1:** Implement, with `store.state.draft` untouched by re-renders.
- [ ] **Step 2:** Verify a question (`what is happening?`) produces an answer and starts no goal; a request (`add a retry to the uploader`) starts one.
- [ ] **Step 3:** Commit `feat(web): make the prompt bar a conversation`.

## Task 20: Diff inspector

**Files:** Create `internal/web/static/views/diff.js`

**Interfaces:** Consumes `api.get("/api/diff?sha=")`, `store.state.inspector`.

Per-file blocks with a folded header `+84 −12 path/to/file.go`, amber for additions and crimson for removals at reduced opacity, `--mono` at 13px, horizontal scroll inside the block only. A commit with more than 400 changed files shows the first 400 and says how many are hidden.

- [ ] **Step 1:** Implement.
- [ ] **Step 2:** Verify a real diff from the demo renders and folds.
- [ ] **Step 3:** Commit `feat(web): read a change in the inspector`.

## Task 21: Swarm and spend

**Files:** Create `internal/web/static/views/swarm.js`, `internal/web/static/views/spend.js`

**Interfaces:** Consumes `store.state.status.swarm`, `.budget`, `.providers`, `.kpis`.

Swarm: one card per agent with its step, live file edits and cost; the collab feed in cyan. Keep the existing topology map's behaviour but not its code if the rewrite is cheaper — decide by reading `internal/web/index.html:690-838` and porting whichever is less risk.

Spend: one figure, `$1.02 of $18.00 today`, a thin bar, then providers and KPIs as `.num` figures. Held money is shown separately and never added to spent.

- [ ] **Step 1:** Implement both.
- [ ] **Step 2:** Commit `feat(web): show the swarm and the day's spend`.

## Task 22: The login screen

**Files:** Create `internal/web/static/views/login.js`

**Interfaces:** Consumes `POST /api/login`, `store.state.auth`.

One centred panel: the mark, `Enter your code`, six character cells that accept paste, a single `Sign in` button, and the throttle message with its countdown. On success, replace the screen with the app without a reload. `POST /api/logout` in the header menu.

- [ ] **Step 1:** Implement.
- [ ] **Step 2:** Verify: wrong code shows the remaining attempts; five wrong lock it and the countdown ticks; correct code enters.
- [ ] **Step 3:** Commit `feat(web): sign in with a six-digit code`.

---

# Phase F — Perfecting it

## Task 23: Accessibility pass

Load `better-accessibility`. Then:
- Every interactive element reachable and operable by keyboard, in DOM order, with a visible ring.
- The rail is a `listbox` with `aria-activedescendant`, or plain buttons in a `nav` — pick one and be consistent.
- The composer is a `textarea` with a label, `aria-describedby` for the hint, and `role="log"` with `aria-live="polite"` on the conversation.
- The needs-you card announces itself once via `aria-live="assertive"` when it appears, and never on every frame.
- `prefers-reduced-motion` verified by toggling it in the browser.
- Contrast checked with the real token pairs.

- [ ] Commit `fix(web): make the app usable without a mouse`.

## Task 24: Responsive and mobile pass

Verify at 320, 375, 768, 1024, 1440 and 2560. At 320px: the composer is usable, the rail and inspector are sheets, the needs-you buttons are visible, nothing overflows horizontally. Verify with a real device or emulation, not by reading CSS.

- [ ] Commit `fix(web): hold together on a phone`.

## Task 25: Performance budget

- First contentful paint under 150ms on loopback: no render-blocking JS, tokens inlined in `<head>`.
- A stream frame applies in under 8ms for 200 goals on a mid-tier machine.
- No layout shift when a live number changes: `tabular-nums`, fixed-width cost column.
- Measure with the browser profiler and record the numbers in the PR body. Do not claim a budget was met without the measurement.

- [ ] Commit `perf(web): keep a frame under the budget`.

## Task 26: `atrui demo`

**Files:** Create `cmd/atrui/cmd_demo.go`, `cmd/atrui/cmd_demo_test.go`

**Interfaces:** `atrui demo [--addr :28784]` serves the real app with a fixed `Status` that reproduces a bad day: three goals, one needing a person with a long reason, a failing wave, a stuck task with a note, a real diff, and spend near the cap. Register it in `main.go`.

This is what makes the design reviewable and every screenshot in this plan reproducible.

- [ ] **Step 1:** Implement with the sample data from this plan's own examples.
- [ ] **Step 2:** Commit `feat(cli): add atrui demo for looking at the app with sample data`.

## Task 27: Docs and release

- Update `CLAUDE.md`: the new routes, the passcode, `atrui demo`.
- Update `docs/DEPLOY.md`: reaching the app remotely, why the code is throttled, and that a public URL needs TLS in front of it.
- Run the full gate: `gofmt -w .`, `go vet ./...`, `CGO_ENABLED=0 go test -race ./...`, and the three cross-builds.
- Merge to `main` and tag `v0.4.0`. Do not restart or update the VPS.

---

## Verification and quality gates

Before any task is called done:

```bash
gofmt -w . && go vet ./... && CGO_ENABLED=0 go test -race ./...
GOOS=linux   GOARCH=amd64  CGO_ENABLED=0 go build ./cmd/atrui
GOOS=darwin  GOARCH=arm64  CGO_ENABLED=0 go build ./cmd/atrui
GOOS=windows GOARCH=amd64  CGO_ENABLED=0 go build ./cmd/atrui
```

Before the branch is called done:

1. Every row of the capability table works, demonstrated on `atrui demo`.
2. A screenshot at 375, 1024 and 1440 of: the rail with a needs-you goal, the feed after a collapse, the composer mid-conversation, the inspector with a diff, the login screen. Nine images.
3. `better-interface` run over the finished app, and its findings either fixed or written down with a reason.
4. The five Review Focus behaviours each demonstrated by hand, in the PR body, with what was typed and what happened.
5. No console errors on any view. No layout shift on a live number. No page scroll at 1024 and above.

## Suggested order and effort

Phase A ~1 day, Phase B ~1 day, Phase C ~half a day, Phase D ~1.5 days, Phase E ~2 days, Phase F ~1.5 days. Phase A ends with a working login; Phase B with a working API (prove it with `curl` before any UI exists); Phase D ends with a shell worth looking at. Do not start Phase E until the shell screenshot at 1440 looks right.

## Skills to load while building

`impeccable` before Phase D, `better-interface` and its six domain skills before Task 23, `verification-before-completion` before any "done", and `test-driven-development` throughout Phase A–C.

---

## Self-Review

- **Spec coverage:** every row of the capability table maps to a task (watch→11, ask→8/19, answer→6/18, start→8/10, steer→7, diff→20, ship/rollback→existing, switch→14, budget→9, details→17/20, recover→9, phone→24). Brand kit coverage maps to Task 13 (tokens), 14 (layout), 18 (voice), 23 (a11y) and the credit line in 14.
- **Step scan:** no step says "handle edge cases" or "add validation" without naming the case or the rule.
- **Type consistency:** `SayResult`, `Controller` and `StatusFeed` are all declared once in Task 5 and consumed by name thereafter. `Controller.SetBudget` is added in Task 9 before Task 10 implements it. No later task re-declares a boundary type.
- **Review Focus:** each of the five has a named task and a concrete check (15, 3, 6, 18, 11).
