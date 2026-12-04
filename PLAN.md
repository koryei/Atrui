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
| Create agent | `POST /agents` `{definition:{id,version,name,instructions,skills,tools,...}}` -> `201` Agent with `agent_id`; an existing id answers `409 agent_exists` |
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

## Brand pass - Obsidian Forge (branch `feat/obsidian-forge-brand`)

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

