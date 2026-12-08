# Atrui plan

## Pass 1 - Contracts & wiring (done)
Public contract (`interface.go`) and a lightweight stub (`impl_*.go`) for each of the six packages, the `atrui` CLI (`init`, `start`, `status`, `seats`), the example 20-seat roster in `swarm/seats.yaml` and example tickets.

## Pass 2 - Make it real (done)
1. `pool`: SQLite persistence of seat states, the 5-hour usage window and cooldowns; hot-swap failover.
2. `sandbox`: real `git worktree` per ticket with file-scope locks and cleanup.
3. `harness`: Codex and Claude CLI runners with timeouts and 429 detection.
4. `blackboard`: safe `TASKS.jsonl` handling, acceptance gate, fast-forward merge, `git revert`.
5. `notify`: Discord and Telegram with two-way replies.
6. `cmd/atrui`: the work loop (claim, run, merge, fail over on 429, alert a human after 3 failures).
7. `web`: dark live dashboard.

## Pass 3 - Production polish (done)
Strict `.gitignore`, MIT license, README, `atrui seats login`, three-platform cross-compile check, race-detector test run, branch pushed to GitHub.

## Pass 4 - Waterfall router, budget guard, API adapters (done, merged as PR #1)
API accounts with tiered waterfall routing and failover, an exact spending ledger with daily, total and global ceilings, a dependency-free OpenAI-compatible agent loop plus an OpenCode runner, a `runaway_run` alert, `blackboard.RunnableTickets()`, account mode in the work loop, `.env` loading, and the dashboard's accounts view.

## Pass 5 - 10 accounts, $60/day, burst workers (done, merged as PR #2)
Branch `feat/pass5-10acct-60day`.
1. Roster: `vibe_1` removed; `agentrun_1..10` with `tier1_particle` $1/day and `tier2_openai` $5/day per account, $60/day global, sleep at 95% ($57) until midnight UTC.
2. `pool`: per-tier daily caps, tier-aware pausing, global sleep line.
3. 24 workers by default, 4 parallel test runs (`testGate`, `--max-concurrent-tests`), breaker 15 turns / $1.00.
4. `harness`: `max_completion_tokens` with automatic fallback to `max_tokens`.
5. `swarm/TASKS.jsonl` is now Atrui's own 15-ticket v1.0 plan; `atrui init` copies `swarm/TASKS.example.jsonl` instead.

## Pass 6 - Native AgentRun Cloud adapter (done, merged as PR #3)
Branch `feat/pass6-agentrun-adapter`.

### Why
Pass 4 and 5 assumed `AGENTRUN_BASE_URL` was an OpenAI-style chat server. Reading the real project
(`github.com/Parcha-ai/agentrun`, Apache-2.0, checked 2026-12-02) showed that AgentRun Cloud is an
**agent platform**: you create an agent, start a run on it, and poll the run. It does the model calls and the
tool use itself, on its own machine, and bills the run to the workspace's credits. The chat-style gateway is
only a separate, optional feature of the self-hosted server. So accounts need their own adapter.

### The verified contract (source: the repo's `/v2` OpenAPI document, the Python and TypeScript clients)
| Thing | Verified value |
| --- | --- |
| Hosted base URL | `https://api.agentrun.ai/v2` (the clients add `/v2` when the address has none) |
| Auth | `Authorization: Bearer <key>`; hosted keys start `ar_live_` |
| Create agent | `POST /agents` `{definition:{id,version,name,instructions,skills,tools,...}}` -> `201` Agent with `agent_id`; an existing id answers `409 agent_exists`. Ids are unique across the service while a workspace sees only its own agents, so each account asks for its own id |
| Start run | `POST /agents/{agent_id}/runs` `{input:{content}, max_cost_usd, file_ids}` -> `202` Run; accepts `Idempotency-Key` |
| Poll run | `GET /runs/{run_id}` -> `status` (`queued`, `working`, `input_required`, `completed`, `failed`, `cancelled`), `poll_after_ms`, `result.final_answer`, `error`, `cost` |
| Cost and tokens | `cost.usd` (null = unknown, never $0), `cost.basis`, `cost.charge_state`, `cost.cap_usd`, `cost.tokens{input,output,cache_read,cache_write}` |
| Files in | `POST /files` `{path,size_bytes}` -> `{file, upload{method:PUT,url,headers}}`, then `PUT` the bytes (the key goes only to the API's own origin) |
| Files out | `GET /runs/{id}/files` (`complete` is false until the final push), `GET /runs/{id}/files/{path}` |
| Stop | `POST /runs/{id}/cancel` -> `202` (usage so far is billed) |
| Errors | `{"error":{"code","message","retryable","retry_after_ms?","details?"}}`; `429 rate_limited` carries `Retry-After`; `402 insufficient_credits` and `402 spend_cap_reached` are the budget errors |
| A run at its cap | `status: input_required` with `pending.kind: "budget"` (the run is parked, nothing more is spent) |
| Models | `vendor/id`: `particle/particle-1`, `openai/gpt-6.2-sol`, `openai/gpt-6.2-astra` |
| Real list prices ($ per million tokens) | particle-1 0.25 in / 0.03 cached / 1.00 out; gpt-6.2-sol 2 / 0.10 / 10; gpt-6.2-astra 8 / 0.40 / 40 |
| Partner credits | claimed in the Console (Billing -> Partner credits, $1,000 offer); runs bill in credits (`credits_charged`) |

### Not verifiable from source (needs one live call; the adapter fails loudly, never silently)
- The frozen hosted contract has **no `model` field** on an agent definition ("the host binds it"), while the
  current open-source server accepts `definition.model` as `vendor/id`. Whether the hosted API takes it is unknown.
- Whether the hosted sandbox can run `go test` (so the `bash` tool is left off; the local acceptance gate decides).
- The exact meaning of `cost.tokens.input` versus `cache_read` for the ledger's token columns.

### Status
Done: provider type, dollar-based ledger (`ReserveRun` / `SettleUSD`), per-tier `run_cap_usd`, the harness contract, REST client, file sync, adapter, dispatcher registration, `cmd/atrui` wiring, the AgentRun roster and `.env.example`, and tests (fake AgentRun server, 429 failover under one second). Tests, vet, gofmt and the three cross-compiles are clean.

### Design
- `provider_type: agentrun` beside `openai_compatible`; `Adapter` named `agentrun` in `internal/harness`.
- Agent per account and model, created once (id derived from a hash of its definition, so a restart reuses it).
- The ledger reserves the run's `max_cost_usd` up front and settles the real `cost.usd` (new dollar-based
  `ReserveRun` / `SettleUSD`); an unknown cost is booked at the reserved worst case.
- Files: the ticket's in-scope files and one small context bundle go up; only files inside `file_scope` come back.
  The local `acceptance_cmd` stays the real gate.
- 429 and budget errors return at once (no waiting), so the pool rotates accounts in well under a second.

## Pass 7 - Agent CLI & event bus, silent workers, cache prefix, many projects, TUI (done, merged as PR #4)
Branch `feat/pass7-cli-bus-tui`. Built in five slices, each its own run of atomic commits
(contract, implementation, wiring, tests) with `gofmt`, `go vet` and `CGO_ENABLED=0 go test -race ./...` green after each.

### Slice 1 - `internal/bus` and the agent CLI
- `internal/bus`: an in-memory publish/subscribe core, a SQLite (WAL) log of every event in `~/.atrui/bus.db`, and a
  Unix-domain-socket server at `~/.atrui/run.sock` (folder 0700, socket 0600, so only the same user can talk to it).
  Requests are one JSON line each way. The bus knows nothing about git or tickets: `cmd/atrui` registers handlers.
- New `internal/contract`: reads a package's `interface.go` once, keeps the exported declarations in memory.
- Commands: `atrui contract <pkg>`, `atrui lock <path>`, `atrui emit <event> "<msg>"`, `atrui ping --ask "<q>"`,
  `atrui done --msg "<commit>"`. Agents learn who they are from `ATRUI_TICKET` / `ATRUI_PROJECT` in their environment.
- `done` runs `gofmt -l`, `go vet ./...` and the ticket's `acceptance_cmd`, then fast-forwards the ticket onto a local
  `stage` branch, pushes `stage` to `origin`, and after every 10 green commits promotes `stage` to `main` by opening
  a PR (`gh`). Merging straight into `main` stays off unless a project says `promote: merge`; global rules forbid
  silent pushes to protected branches.
- "Sub-millisecond" means the daemon's handling time (measured and returned in each reply, tested to stay under
  1 ms for `contract`, `lock` and `emit`). Starting any program costs a few more milliseconds that Atrui cannot remove.
- `ping --ask` needs the orchestrator to answer: it is one particle-1 call (`Harness.Ask`), with a timeout. If no
  daemon or no account is available the command says so at once and the worker carries on with its best guess.

### Slice 2 - Orchestrator, silent workers, guardrails
- particle-1 (tier 1) is the Orchestrator and Wave Reporter: it slices goals into 1-2 file tickets, keeps `STATE.md`,
  and writes digests. Workers use Sol (tier 2); Astra (accounts 6-10) is only for escalations. Routing gets a
  `Route.Prefer` model hint so tier 2 can pick Sol first.
- Workers: `max_completion_tokens` 2048, no narration, commit summary of at most 12 words, reasoning Medium
  (High on a retry or a ticket marked complex). The hosted AgentRun contract has no verified reasoning setting yet, so
  there the level is sent as an instruction only (to be confirmed with a live call).
- `blackboard.ErrUnresolvedBlocker`: a completed run is refused when the diff is empty, adds a stub marker
  (`// TODO`, `panic("not implemented")`, `unimplemented!()`, `todo!()`), touches files outside `file_scope`, or ends with
  a failed `run_check` that was not fixed afterwards. The harness reports tool exit codes; Go decides, not the model.
- Workers never wait for a person: prompts say so, CLI agents run with `CI=1`, `GIT_TERMINAL_PROMPT=0`, and a question
  from a hosted run fails the attempt.

### Slice 3 - Append-only prompt cache
- The gateway builds one frozen system prefix: Worker CLI Contract, then the synced rules file, `SPEC.md`,
  `BRAND_KIT.md`, then every `interface.go` contract sorted by path (bytes), padded to a 128-token boundary (estimated).
- Turn history is only ever appended to. Tool output is cut to a fixed size when it is added; earlier messages are
  never rewritten. A run that outgrows its context stops with a clear reason instead of rewriting history.
- `prompt_cache_key` is sticky per package (`atrui/<project>/<package>`). The cache hit rate is measured from the
  `cached_tokens` the provider reports and shown in the KPIs. 92-97% is a target we measure, not something code can promise.
- The rules text comes from a local file path in the project config (the synced `koryei/Rules` checkout). Nothing is
  fetched from the network and nothing is sent unless the path is set.

### Slice 4 - Many projects, moonshot, portfolio
- `atrui project add|list|remove` (registry in `~/.atrui/projects.yaml`): path, `--daily-budget`, `--mode standard|moonshot`.
  One daemon runs one work loop per project over one shared pool and one shared ledger; each project's daily budget
  is a ledger ceiling in addition to the $60 global one.
- Moonshot / catch-up: when spend is under the target pace, or the project is moonshot, tickets marked complex go to
  Astra; QA suites go to Groundbox only when a Groundbox is configured (T-010 is not built yet, so it stays off).
- `EventMilestoneShipped` writes a verified summary (commits, tests that passed) to `PORTFOLIO.md` in the project.

### Slice 5 - TUI and Wrapped KPIs
- Bare `atrui` on a terminal opens a bubbletea + lipgloss TUI (tabs: Live Threads, Projects, Accounts & Cache; command
  bar `:goal`, `:budget`, `:project`). `atrui start --headless` (and any non-terminal run) keeps today's plain output.
- KPIs computed from the bus event log: cache hit %, $/commit, commits/hour, first-pass merge rate, lines +/-,
  spend per project. Shown in the TUI and on the :3000 dashboard.

### Pass 7 status
All five slices are built and tested with stand-ins. Differences from the design above:
- `atrui done` verifies (gofmt, vet, acceptance) and records the commit message; the ff-merge onto `stage`, push and
  promotion happen when the agent's run ends, through the same gated merge as every other ticket.
- The KPI maths lives in `internal/kpi`; `web.Status` gained `Projects` and `KPIs`.
- Not verified live: `gh pr create`, pushing `stage`, the hosted AgentRun reasoning field, the TUI on a real terminal.
- Groundbox QA routing: `projects.Project.Groundbox` / `pass7.Groundbox` exist, nothing acts on them (T-010).
- Per-project workers: each project's loop gets `--workers` workers; shared accounts cap real concurrency.

## Next
- Run the v1.0 board: `cp .env.example .env`, fill in the keys, `atrui start`.
- Confirm the prices and model ids in `swarm/seats.yaml` against your own AgentRun price list before the first long run (they are AgentRun's list as read on 2026-12-02).
- Re-run the live smoke test after the route/backoff fix (see "Pass 8"): one small ticket on one account, to confirm the run starts, and to settle how the hosted API counts cached tokens. The hosted API accepted `definition.model` on create; the vendored spec says it should refuse one.
- Try it for real: one API account with a real key, one seat with a real Codex login, then a real Telegram or Discord chat.
- Confirm the Claude CLI flags and Codex's reasoning config key.
- Consider `max_concurrent_tests` as a `seats.yaml` setting, and gating the Codex/Claude seat runs too.
- Consider a seat-level "cooldown on a missing login" instead of burning ticket attempts.
- Later: `boat.dev` VM sandboxes (tickets T-009 to T-012 start this).

## Pass 8 - Fixes from the first live smoke test (branch `fix/agentrun-routes-and-backoff`)
The first real run (one account, real key) showed two problems in the hosted API, both fixed and covered by tests with a fake server; neither is confirmed against the live API yet.
- **404 when starting a run:** the route `POST /agents/{agent_id}/runs` is right (checked against the vendored `agentrun-v2.openapi.json`, 2026-12-03). The cause was the id: the path used the id Atrui asked for instead of the `agent_id` the create answer carries. Now the returned id is used; an existing agent (409) is read back with `GET /agents/{id}`; a 404 at start looks the agent up again once.
- **503 on file upload:** `502/503/504` are retried in `arClient` (3 repeats, 1 s doubling, or `retry_after_ms`/`Retry-After`, capped at 30 s; shutdown stops the wait). If uploads still fail (or answer 501), the files the ticket may change travel inside the run's message when they total at most 64 KB; the read-only context bundle is left out. Bigger sets wait for the upload service.
- **Attempts:** an outage that outlasts the repeats is `Result.Unavailable`. The orchestrator hands the ticket to the next account, or puts it back on the queue with the attempt returned, and rests the account 30 s, doubling per outage in a row, up to 10 min (`cmd/atrui/outage.go`). The pool needed no change: `FailoverAccount` already takes a rest time.
- Data: `swarm/TASKS.jsonl` in git already has every ticket `todo`; `blocked` only exists in the working copy of the machine that ran the test (the file is rewritten while running).

### Pass 8, second round (branch `fix/stage-base-files-limit-settlement`)
Findings from the second live run (1 account, real key; AgentRun's billing page showed $0.31 really spent against about $7 Atrui had booked):
- **Stale `stage`:** see CLAUDE.md. Fixed in `orchestrator_stage.go` / `orchestrator_ticket.go`; a test reproduces the exact failure message.
- **Held versus settled charge:** `awaitSettled` in `impl_agentrun.go` (2 min, every 2 s). Costs about 40 s of waiting per ticket; booking asynchronously is a later improvement.
- **File allowance:** `GET /capabilities` limits (`max_files_per_run`); `uploads.fitTo` ranks files, `fetchChangesExcept` protects unsent files.
- **Still unconfirmed live:** that the file limit explains `agent_not_runnable` on folder-scoped tickets; whether the hosted API settles within 2 minutes every time.
- **Ideas not built:** stop retrying a failure AgentRun marks `retryable: false`; settle charges in the background; a `atrui doctor` preflight (key, limits, stage state); a ledger repair command (the VM's `.atrui/pool.db` now over-counts spend).

## Rules of the road
- Pure Go, `CGO_ENABLED=0`; must cross-compile to linux/amd64, darwin/arm64, windows/amd64.
- Atomic commits in the order: contract, implementation, wiring, tests (see CLAUDE.md).


## V1.0 human UX round (done on `feat/v1-human-ux`)

1. Zero-friction start: bare `atrui` opens the workspace; keys already in `.env` connect by themselves, otherwise a ten-second guide (`atrui connect`).
2. One sentence in, work out: the prompt accepts `@file`, folders and links; the planner cuts the goal into tasks that carry the goal and attached text; workers build, the project's tests run, commits land.
3. Plain-English progress in the terminal and the browser (threads, feed, spending, details on demand), shareable by invite link.
4. Verified with `CGO_ENABLED=0 go test -race ./...`, `go vet ./...`, gofmt, cross-builds (linux/amd64, darwin/arm64, windows/amd64) and a pty smoke run.

Left for later: provider on/off switch, live runs against real providers, planning with subscription seats only.

## Screenshots and docs round (done on `docs/screenshots-and-readme`)

- `docs/images/` holds ten pictures used by the README: four of the terminal workspace (workspace, providers, projects, connect guide) and six of the web dashboard (workspace, providers, projects, change viewer, details, phone width).
- They show **sample data**, not a live run. The terminal pictures are drawn by the real `internal/tui` model fed by a throwaway demo data source; the web pictures are the real `internal/web/index.html` served with sample JSON and captured in Chrome. The throwaway helper programs are not kept in the repo; redo them when the look changes.
- Small fixes found while looking: the invite flash text in the terminal now says the link is above, and "See changes" no longer misaligns task rows on a phone.
- `docs/ADVANCED.md` no longer calls the dashboard read-only or localhost-only, drops the "v0.1" and "Pass 7" wording, and describes invite access.


## Live swarm theater (branch `feat/live-swarm-theater`)

- `bus`: event names `agent_spawned`, `agent_collab`, `agent_stream`, `agent_finished` (data keys documented in `interface.go`).
- `harness`: `Request.OnProgress` (`Progress`: file with +/- lines, check start and verdict with the output tail, plain steps). Gateway `write_file` / `run_check` and AgentRun's write-back report through it; line counts compare lines as a bag, not in order.
- `cmd/atrui`: `swarm_publish.go` (spawn, finish, progress, collab; a worktree watcher for Codex/Claude seats, every 2 s through `git diff --numstat` plus untracked files), `daemon.go` turns `contract`, `lock`, `ping` and `done` into messages (the `done` hand-off and QA verdict), `swarm.go` is the tracker fed from the bus. `fleet.Status` fills `Status.Swarm`.
- `web`: `GET /api/swarm/stream` (SSE, whole view per change, 150 ms coalescing, 10 s heartbeat, ends on shutdown); `Options.Swarm`; Swarm tab with project filter, agent cards, collaboration feed and a live drawer. Also fixed: `Shutdown` called twice panicked once streams exist.
- `tui`: `4 Swarm` (cards side by side up to 3 columns and 2 rows, collaboration feed, `p` cycles all/each project). Cards keep one column free: a line that fills the terminal edge to edge tore the boxes in a pty capture.
- **Visual swarm theater (branch `feat/visual-swarm-theater`):** the same data, drawn as a control room.
  - `web`: `SwarmView.Orchestrator` (name, model, busy) and `History`; the Swarm tab opens on an SVG topology map (orchestrator with a pulse ring, workers grouped by project, dashed animated edges and floating pills for collab messages of the last 8 s, QA and Stage boxes), a grid of mini terminals streaming each agent's edits and test tails, and a full-screen drawer per agent. Respects reduced motion; works at 390 px.
  - `cmd/atrui`: `swarmTracker` keeps a replay history (12 agents x 20 stream lines), the orchestrator model (`orchestratorModelOf`) and when it last spoke; the merge verdict is now QA to Stage; `fleet.Status` fills `History`.
  - `tui`: `4 Swarm` is an orchestrator bar over side-by-side panes (up to 4 columns, 2 rows from 40 lines high) with the active file, step, time/cost and handoffs; `r` cycles live, 1x, 5x, 20x. `replayView(sw, t)` is a pure filter and the replay clock moves by real time x speed through `replayTickMsg` (tests inject the time).
  - Known: stream cards show counts and test tails, not code (progress events carry no code, on purpose); replay covers only the recent history; screenshots show sample data; not run against a live daemon with real Codex/Claude seats.
- Not verified live: a real Codex/Claude seat through the worktree watcher, a long-running browser session on a real daemon, AgentRun file events (they arrive at the end of a run, because AgentRun hands files back only then).


## Pass 9 - Multiplayer swarm theater, relay, safety controls, Remy.plus (branch `feat/swarm-theater-multiplayer`)

1. Live swarm theater: already delivered in the two swarm-theater passes above (events, web and terminal views, drawer).
2. **Replay build:** `internal/kpi` `Timeline` saves keyframes per goal in `.atrui/timeline.db` (3000 per goal, then milestones only); `GET /api/goals/{id}/replay`; the page plays them at 1x/5x/20x with long pauses capped.
3. **Presence and attribution:** in-memory presence (20 s), `GET/POST /api/presence`, header badges and per-goal focus chips; goals and actions carry the person's name (invite label, or `git config user.name` for the owner). The "cursor" is the open goal.
4. **Relay:** new `internal/relay` (server + tunnel, JSON frames over one WebSocket, `github.com/coder/websocket`, the project's only new dependency). `atrui relay [--url]`, `atrui serve-relay` (reads `$PORT`; `Procfile`), `.atrui/relay.json` (0600). Room name = hash of a private key. Relayed requests always carry `X-Forwarded-For`, so the dashboard never treats them as the owner. `index.html` now asks for `api/...` relative addresses. Folder mode (`/r/<room>/`) shares one web origin between rooms; `--subdomains` isolates them.
5. **Safety controls:** `blackboard.Board.RevertCommits` (all or nothing), `POST /api/goals/{id}/rollback` and `/ship` (owner/collaborator, two taps in the page), goal completion (`goal.completed`), per-project `preview_cmd` / `preview_url`, `goal.rolledback` / `goal.shipped` events. Ship = a pull request of only the goal's commits cherry-picked onto a branch from `origin/main`; nothing is pushed to `main`.
6. **Remy.plus:** `POST /api/v1/remy/dispatch` (collaborator, Bearer only, `request_id` makes retries safe) and `GET /api/v1/remy/digest` (any invite; deterministic plain-English `summary` and `speech`).

Not verified live: a real relay host (app.atrui.tech, Heroku), a real GitHub pull request from Ship, a real preview deploy, the live Remy.plus service, a long browser session. The relay operator can read relayed traffic (no end-to-end encryption). Spending is not broken down per goal in the digest.

## Brand pass - the Atrui kit (branch `feat/obsidian-forge-brand`)

- `BRAND_KIT.md` at the root: palette, type, shape, status pills, voice, terminal rules. Short on purpose, because agents read it.
- Logo: an amber orchestrator node branching into three parallel workers (`docs/images/logo.svg`, `site/assets/`).
- Terminal, dashboard and `atrui.tech` share the tokens; state is always a symbol or word next to the colour.
- `BRAND_KIT.md` reaches every agent: gateway runs through the frozen prefix, AgentRun runs through the first slot of `ATRUI_CONTEXT.md`.
- Open: retake the six terminal screenshots with the new palette.

## Seven principles pass (branch `feat/seven-principles`)

- `BRAND_KIT.md`: the seven principles and Crimson `#EF4444`.
- Terminal: raw errors behind `ctrl+d`; every view fits its height (tested).
- Dashboard: tabular figures page-wide, plain network errors, no shadows (tested).
- `atrui.tech`: one viewport on desktop at every size from 1280x720 to 2560x1440, text at 12px or more, flat surfaces, a screen-height-aware scale unit, 44px touch targets on phones, `site/site_test.go` as a guard.
- Open: a measured latency badge (only if the daemon reports a real figure); retake screenshots.


## Pass 10 - An Atrui that knows its projects, wastes nothing and solves its own problems (planned, not started)

Branch for this document: `docs/plan-self-aware-atrui`. Nothing below is built yet.

### Why (what the first overnight run on Remy showed)

One real goal ("Finish V1 as described in @V1.md.") was cut into about six tasks. Two passed and reached `stage` at $0.03 to $0.14 each. One was blocked after three tries. What the blocked one teaches:

1. **Atrui retries what cannot work.** The agent said, in plain words, that it could not verify a live delivery from an outside service. Atrui sent it back twice more. Each try holds $1.00 for a while and really costs a few cents, and the answer was always going to be the same.
2. **Atrui plans tasks that no agent can finish.** "Prove it works against a real outside service" cannot be shown by a sandbox and a test command. The planner needs to know that, and put such checks on a person's list instead of on the work queue.
3. **Atrui forgets what it was told.** `V1.md` was dropped from every task (fixed in v0.1.8). Six test and doc files were withheld because they contain key-looking text (usually fake keys in tests), so the agent could not see the very tests it had to satisfy.
4. **Atrui does not know what it is looking after.** It has a list of folders (`projects.yaml`) with a daily limit and a mode. It does not know what each project is for, what has been tried, what failed and why, or what the whole portfolio costs per merged commit.

The four goals: Atrui understands its projects, it is faster, it stops losing money, and it finds a way round a problem before it asks a person.

### What I cannot know yet

I have no timing or waste figures from the live server. The speed and money work therefore starts by measuring (slice 0). Every number in the "expected effect" lines below is a hypothesis to confirm, not a result.

### Slice 0 - Measure first (small, no behaviour change)

- Record, per ticket, how long each stage took: waiting in the queue, worktree and install, the agent run, waiting for the charge, the test gate, the merge. Events already exist for most of it; add the missing ones to the bus.
- Record money in three buckets per goal and per project: **merged** (the run ended in a commit on `stage`), **wasted** (the run's cost for attempts that never merged) and **held** (set aside, not yet known). The headline figure is `wasted / total` and the cost of one merged commit.
- `atrui report` prints both for the last day and the last week, in plain words; the TUI and dashboard show them on the Projects view.
- Pull the real numbers from the VPS (`~/.atrui/bus.db`) once, so slices 1 to 6 are ordered by what actually costs the most time and money.

### Slice 1 - Stop paying for hopeless retries (biggest money win, smallest change)

Give every failure a **kind**, decided by plain rules, no model call:

| Kind | How it is recognised | What Atrui does |
| --- | --- | --- |
| environment | the check exited 126/127 (done) | block after one try (done) |
| cannot-do | the run wrote 0 files and the agent's own summary says it cannot, could not or is unable | no further tries; go to slice 2 |
| tests-failed | the check ran and failed | retry, but pass on the failing test's name and the earlier diff, not only the last line |
| repeated | the same failing test (or the same message) twice in a row | no third identical try; ask for a diagnosis first (below) |
| nothing-to-commit | empty diff, agent did not say it could not | one retry with a stricter instruction, then stop |
| outage / rate limit | already handled (attempt given back) | unchanged |

`FailureKind` lives in `internal/blackboard` (it already owns `AcceptanceError` and `ErrUnresolvedBlocker`); the response table lives in `cmd/atrui/orchestrator_ticket.go` next to `fail`. Tests: one per row, with the Remy messages as fixtures.

Expected effect: the Remy task would have cost one run, not three, and would have reached a person a few minutes earlier.

### Slice 2 - Planning that knows what an agent can prove, and a way round a blocked task

- **Planner rules** (added to the planner's standing instructions and checked after it answers): every task must be provable by the project's own test command, with no real outside service, real device or real login. Anything else becomes a **person's check**: it is listed in the goal's report as a checklist ("Open a real webhook from Stripe's test mode and confirm it arrives"), is never queued, and never counts as a failure.
- **Check after planning:** a task whose `acceptance_cmd` is empty, or whose description asks for live verification, is split or rewritten before any worker starts. This is a cheap rule-based pass first; a model call only when the rules are unsure.
- **Find a way round (the "solves problems" step).** When a task ends as cannot-do or repeated, Atrui does one extra step before asking a person: a single read-only run on the strong tier, given the task, the agent's own explanation and the failing output, asked to answer in a fixed shape: *what is the real obstacle*, *the smallest part that can be built and tested here*, *what only a person can check*. Atrui turns the answer into a smaller replacement task (built and tested against a local fake) plus a person's check. Capped at $0.25 per blocked task, one rescue per task, never nested. If the rescue also fails, the person gets the diagnosis, not just the error.
- **Stop-loss for a goal:** if two of the first three tasks end in the same failure kind, Atrui pauses the rest of the goal and tells the person one sentence, instead of running every task into the same wall.

### Slice 3 - Money that cannot leak

- **Per-ticket cap across attempts:** the breaker today limits one attempt. Add a ticket cap (default $0.50 of settled cost; a pending charge counts at the median of the last real runs, not at the $1 hold). When it is reached the ticket is blocked with a summary of what the attempts did.
- **Per-project circuit breaker:** two environment or cannot-do failures with the same signature pause that project's workers until a person answers, so one broken machine cannot burn the day.
- **Never count a hold as spending** in anything a person reads (partly done in v0.1.6; extend to the report and the dashboard budget bar).
- **Waste alert:** when wasted money passes 30% of the day's total, one calm alert with the top cause.
- Open decision for the owner (see below): the daily limits currently reserve each run's full $1 cap, so a $3 tier day allows three runs at once even though runs cost about $0.10. That wastes speed, not money.

### Slice 4 - Atrui knows its projects and what they do

- **A profile per project**, derived with no model call and stored in `<project>/.atrui/profile.json`: name, one-sentence purpose (first paragraph of the README, else the package or module description), languages and tools found, the test command Atrui will use and whether the baseline passes, size, branch state (`stage`, open PR), and the last known state of each goal (done, blocked, waiting on a person), with money spent per goal.
- **Optional one-line override:** a person may write `.atrui/about.md` (a few lines: what this project is, what matters, what to leave alone). It wins over anything derived. No model call is needed for either file; the profile refreshes when the project's `HEAD` moves.
- **A portfolio view:** `atrui projects` prints one row per project (purpose, goals done and blocked, spend today, cost per merged commit, waste). `PORTFOLIO.md` is built from the same data. The Projects view in the TUI and the dashboard show it; "how many projects do we have" is the row count, "what do we do" is the purpose column.
- **Used by the work, not only shown:** the planner and every worker receive the project's profile (purpose plus `about.md`) at the front of the frozen prompt prefix, so the cache still hits and every agent knows what the project is for. A goal typed without naming a project is routed by comparing it with these purposes, and Atrui asks which project only when two match equally.
- `internal/projects` keeps owning the list; the profile reader is a new small package (`internal/profile`) with its own `interface.go`.

### Slice 5 - A memory of what worked

- `<project>/.atrui/lessons.jsonl`, append-only: *what went wrong* (failure kind plus a short signature), *what finally worked* (the rescue's answer, a person's reply, or a later success), and what it cost. Written automatically when a blocked task later merges or a person replies.
- When a goal is planned, and when a task starts, the few most similar lessons are added to the prompt (never more than about 1 KB), so a mistake is made once per project, not once per night.
- A person can read and delete lessons (`atrui lessons`); nothing in it is sent anywhere except to the agent that works on that project.

### Slice 6 - Faster, once slice 0 says where the time goes

Ordered by my current guess, to be re-ordered by the numbers:

1. **Plan while the baseline runs.** Today the project's tests run first (up to 15 minutes) and only then is the goal planned. Planning does not need the result; only starting paid work does. Run both together and hold the workers until the baseline passes.
2. **Quick gate, full gate.** On a project with thousands of tests (Remy has 3,628) running everything for every one-file change is the slowest step. Run the tests the ticket names (or the files it changed) as the quick gate; run the full suite on `stage` before each push and before a pull request. If the full run fails, Atrui finds the commit that broke it, takes it off `stage` and puts the ticket back with the failure. Needs an owner decision (below), because it changes what "tested" means.
3. **Prepared worktrees.** Keep one worktree per project already installed, and make new ones from a copy of it (a clone with shared files) instead of installing again.
4. **Admit work by expected cost.** Count a run against the daily limit at its expected cost (median of recent settled runs) while keeping the worst case (sum of holds) under the real account balance. More runs at once, same ceiling on losses.
5. **Narrow the "looks like a secret" rule.** Today a file with a key-shaped string is not sent at all, so the agent cannot see tests it must pass. Send the file with only the matching text replaced by `[REDACTED]`, and never write a redacted file back. Keep refusing files that are secrets by name (`.env*`, private keys).

### Order, size and rules of the road

Slices 0, 1 and 2 first (they decide everything else and carry most of the money win), then 3, 4, 5, 6 in that order unless slice 0 says otherwise. Each slice follows the repository's commit order: A types and `interface.go`, B `impl_*.go`, C wiring, D tests, then docs. Every slice keeps `CGO_ENABLED=0 go test -race ./...`, `go vet` and `gofmt` clean, goes through its own branch and pull request, and is released as its own tag so the VPS can pick it up with `atrui update` between runs. Slice 1 alone is about a day's work and is safe to ship first.

### Decisions I need from the owner

1. **Quick gate then full gate (slice 6.2).** Recommended: yes for projects with more than about 500 tests; a project can opt out in `.atrui/test-cmd`. The cost is that a broken commit can sit on `stage` for a short while before the full run catches it.
2. **Count holds at expected cost (slice 6.4).** Recommended: yes, with the worst case still capped by the account balance. The cost is that the daily number is a target, and a very bad day could pass it by the difference between held and real cost.
3. **Rescue spending (slice 2).** Recommended: automatic, $0.25 per blocked task, once. Alternative: ask a person first, which is safer and slower.
4. **Where "what we do" comes from (slice 4).** Recommended: derived from the project itself, with an optional `.atrui/about.md` you can write in a minute. Alternative: a required field in `projects.yaml`.

### Done means

Replaying the Remy overnight run's three failures as tests: the "real outside service" task stops after one try, becomes a smaller testable task plus a person's check, and costs less than a third of what it did; `atrui projects` shows Remy's purpose, goals and spend; the report shows wasted money as its own number.


## Pass 11 - Goals that keep going until they are really done (built)

Branch `feat/continuous-goal-loop`. Details for people are in `docs/ADVANCED.md`
("Goals that run in waves until they are really done").

- A goal record carries `Wave`, `Phase` (building, auditing, qa, paused, stalled,
  verified), the goal's own words (`Text`) and loop bookkeeping. `Phase != ""`
  means the goal is run by the loop; older goals keep the old rule (done when the
  last task merged).
- `cmd/atrui/goal_loop.go` is the loop: `advanceGoal` is called by the worker that
  merged a wave's last task and by a background ticker (`goalLoop`, every 30 s,
  not in `--once` runs) that carries goals on after a restart or a pause.
  `goal_facts.go` gathers what the reviewer sees; `goal_audit.go` holds the two
  reviewer questions; `goal_qa.go` has the build, test and leftover checks.
- "Done" (`Completed`) is set only after the final check, so ship and rollback
  stay locked until then.
- Persistence is the goal log (`.atrui/goals.jsonl`), the ticket board and the
  event log in SQLite; goals themselves are not stored in SQLite.
- Not run against a live provider or a live daemon: tested with scripted
  reviewers, a stand-in AgentRun service and real git repositories.

## Pass 12 - Rust and WebAssembly, tier pins, a measured socket (built; v0.2.0)

Branch `feat/v020-craft-and-rust-support`. For people: `docs/ADVANCED.md`
("Rust and WebAssembly", "Choosing the model for some work", "How fast the
agents' commands are").

- Rust: `cmd/atrui/rust.go`, cargo-aware failure reading in
  `internal/blackboard/impl_telling.go` and `impl_failure.go`.
- Tier pins: `pool.Route.Pin`, `.atrui/tiers`, `tier:` in a goal.
- Speed: `internal/bus/impl_latency.go`, the two benchmarks, `atrui status` and
  the dashboard footer.
- Not built: a TUI footer figure for the socket speed (the screens are fitted to
  the terminal's height, so a new line was left out); reusing a Rust target
  folder between tickets' worktrees.

## Brand pass 2 - "Phosphor" console (planned 2026-12-07, built 2026-12-08 on `feat/phosphor-brand`; the console, terminal, site, relay page, Discord cards, mark and share image are done; screenshots and the A/B pick remain)

**Goal:** the web console looks as polished as the owner's reference dashboard (green
`[Overview]` screenshot: dark green-grey ground, one phosphor-green accent, mono labels,
pixel figures, dithered dot-matrix charts and bars). The owner is fine replacing the
the old brand kit to get there. Layout already matches (PR #86: sidebar, bracketed
title, KPI panel, two charts, goals table); what is missing is the *surface*: colour,
depth, density, chart texture and the small details.

### What the reference does that we do not (from the screenshot)

| Area | Reference | Ours today |
| --- | --- | --- |
| Ground | green-tinted charcoal, sidebar a step darker (sampled ~`#1F2420` sidebar, `#232824` panel, `#252A26` page) | near-black `#09090B` with `#111114` panels: flat and cold |
| Accent | one phosphor green for everything "good/active" | amber primary + emerald + cyan + crimson, so four colours compete |
| Charts | area chart whose dots are dense at the top and thin out downward (dither fade), crisp outline on top | every lit dot is the same, so the area reads as a grid |
| Bars in tables | dot-matrix fill with a dithered ragged end, % in mono beside it | solid segment bar |
| Pills | outlined, tinted, mono word, rectangular-ish (radius ~8px) | round pills with a symbol |
| Labels | mono, sentence case, muted (`Eval Pass Rate`, `Agent Health`) | mix of sans and mono |
| Nav | active item: soft green fill, a light streak on its right edge | amber left bar |
| Sidebar extras | section labels in small caps, budget card with a hatched header, user card at the bottom, collapse button | budget tile only |
| Controls | small outlined buttons in panel corners (`Yearly ⌄`, `View all`, `Filter`, `Export`) | none in panels |
| Header | search field, bell, avatar on the right | project picker, live pill, money |

### Decisions (owner, 2026-12-07)

1. **Colour: as few as possible.** "Too many colours will ruin it." One accent, phosphor
   green, for everything active, good or selected. Greys for everything else. Crimson
   stays only where a person must act or something is destructive (failed, stuck, cancel,
   the second tap of a safety control), always with a word or symbol. Amber and cyan are
   dropped as colours: "costs money", "waiting" and "handoff" are told by words, icons and
   grey tones instead. Charts are green only (spending included).
2. **Scope: everything at once**, in one branch with small commits: web console, terminal
   UI (`internal/tui`), site (`site/`), relay home page (`relay-worker/` and its Go copy),
   Discord cards (`internal/notify`), logo and favicon, `og-image`, screenshots.
3. **Decoration: A/B test it.** Build both looks of the two contested details (the light
   streak on the active nav item, the hatched budget-card header): A = flat, B = with
   them. Switch with `?look=a|b` on `atrui demo` (stored per viewer in localStorage, not
   shipped as a setting), screenshot both at 1920x1080 side by side, the owner picks, the
   loser is deleted before merge.
4. **Name: no palette name** (the old one read as AI-made). No marketing name for the palette:
   `BRAND_KIT.md` is titled "Atrui brand kit", the tokens get plain names
   (`--ground`, `--panel`, `--line`, `--text`, `--accent`, `--alert`). Remove the old
   old name from every file (`grep -rn "Obsidian Forge\|Forge Amber\|Signal Emerald\|Electric Cyan"`).

### Steps (one branch, small commits; console first, then the other surfaces)

1. **Tokens** (`internal/web/static/tokens.css`): new ground (`--ground`, `--side`,
   `--panel`, `--panel-2`, `--hairline` all green-grey), `--accent` green with a 4-step
   ramp (dim dot, mid, lit, text), status tints, text greys re-checked for 4.5:1 on the new
   panel. Sample exact hexes from the reference at full size rather than guessing; verify
   contrast with a script. Keep old token names as aliases for one commit so nothing
   breaks, then remove them.
2. **Primitives** (`app.css`): panel radius ~14px with a 1px lighter top-edge border for
   depth (no shadows), pills (outlined, mono, radius 8px), buttons (small outlined
   secondary; green primary with dark text), fields, nav item active state, sidebar
   section labels, focus ring in the accent.
3. **Charts** (`views/charts.js/css`): dither fade: dot density and opacity fall off with
   depth below the line (e.g. Bayer 4x4 threshold on depth ratio), lit top row full
   brightness, outline in the accent; a corner control (`24 h` / `7 d` toggle only if the
   data exists, otherwise none). Hover tooltip box like the reference's `us-east` card.
4. **Table bars:** a `dotBar(value)` helper (dot-matrix fill with a dithered end + mono
   percentage) used by the goals table progress and Spend's per-project and provider
   tables; status pills per reference.
5. **Sidebar:** section labels, collapse to icons (`«`), budget card with hatched header
   and dot meter, owner card at the bottom (role: owner / viewer / collaborator from
   `/api/me`).
6. **Header:** goal search moves to the header (Cmd/Ctrl-K focus), project picker and
   live state kept but restyled as small outlined controls.
7. **Pass over every view** (Overview, Swarm, Spend, Settings, login, drawer, diff,
   replay, composer) to remove leftover amber/emerald/cyan literals (about 45 hard-coded
   colours across the CSS files, counted today) in favour of tokens.
8. **Docs:** rewrite `BRAND_KIT.md` colour/shape/pill sections; update `CLAUDE.md`;
   retake `docs/images/web-*.png`.

### Things that will break and need updating

- `internal/web/web_test.go` brand guards (font list, no shadows, required classes).
- `internal/tui/timeline_test.go` (asserts the brand hexes) and
  `internal/notify/impl_discord_log_test.go` (embed colours: the card edge becomes
  green / grey / crimson).
- `site/site_test.go` rules (no gradients, palette) and the relay home-page byte-for-byte
  copy test (`relay-worker/src/home.js` vs `internal/relay/impl_home.go`) plus the brand
  file drift tests.
- Terminal screenshots (`docs/images/terminal-*.png`) and web screenshots both retaken.

### Other surfaces (after the console)

9. **Terminal:** `internal/tui` styles to the new palette (green accent, greys, crimson
   only for needs-you); the ASCII mark's amber-to-cyan colouring becomes a green ramp.
10. **Site and relay home page:** palette, buttons, install box; redeploy both with
    `npx wrangler deploy` only after the owner approves.
11. **Discord cards:** edge green (done / working) or crimson (needs you); grey for
    neutral batches.
12. **Logo, favicon, og-image:** recolour the mark to the green ramp; rebuild
    `site/assets/og-image.png` from `docs/brand/og-image.html`.

### How we check it is done

- Side-by-side screenshot of `atrui demo` at 1920x1080 against the reference.
- Width checks 320-2560, click-through walkthrough and the page audit (all exist in the
  local harness), contrast script on every text/background pair.
- `gofmt`, `go vet ./...`, `CGO_ENABLED=0 go test -race ./...`.
