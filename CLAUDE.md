# Atrui — Project & Architecture Rules

## Overview
Atrui is a fast, single-binary open-source CLI and daemon written in **Go** that pools multiple AI subscription seats (e.g., 20x ChatGPT Business seats) to run autonomous coding agents 24/7 with zero rate-limit downtime.

## Non-Negotiable Technical Constraints
- **Pure Go (`CGO_ENABLED=0`)**: Never use CGO dependencies (e.g., NO `mattn/go-sqlite3`). Use `modernc.org/sqlite` for SQLite and Go standard library `net/http` for the `:3000` dashboard. Every build must cross-compile cleanly to `linux/amd64`, `darwin/arm64`, and `windows/amd64`.
- **Bare Minimum v0.1 Scope**: No user auth, no multi-tenant bloat, no heavy frontend frameworks. Keep the `:3000` dashboard as a clean, embedded single-page HTML/JS view (`//go:embed`).
- **Deep Black-Box Modules**: Every package under `internal/` must expose a minimal `interface.go` (its "USB port") and hide all implementation details in private `impl_*.go` files (never a leading underscore: the Go toolchain silently ignores files starting with `_`). Packages must never import another package's private logic—only its exported interfaces/types.

## Package Boundaries (`internal/`)
1. `internal/pool`: Seat registry (`seats.yaml`), 5-hour rolling usage tracking, `429` cooldown timers, and instant hot-swap failover to reserve seats.
2. `internal/sandbox`: Isolated execution environments behind `Environment` interface (`impl_worktree.go` for local `git worktree` + file-scope locks in v0.1; pluggable for `boat.dev` VMs later).
3. `internal/harness`: Pluggable headless CLI agent runners (`impl_codex.go` spawning Codex CLI with isolated `CODEX_HOME`, plus clean interface support for `claude` CLI).
4. `internal/blackboard`: Atomic ticket queue (`TASKS.jsonl`), `SPEC.md` reader, file-scope collision checker, test gate, and fast-forward merge / `git revert` handler.
5. `internal/notify`: Two-way Discord/Telegram webhook notifier for `ASK_HUMAN` triggers (3x ticket failures or completed milestones).
6. `internal/web`: Read-only `:3000` live status server exposing seat states, cooldown timers, active worktrees, and recent atomic commits.

## Coding & Verification Standards
- Keep functions short, idiomatic, and concurrency-safe (`sync.Mutex` / channels).
- Run `CGO_ENABLED=0 go test ./...` after every change.
- Commit in small, atomic, single-concern commits (`feat(pool): ...`, `feat(sandbox): ...`).

## Strict Atomic Commit Protocol (MANDATORY)
Never bundle multiple files, layers, or features into a single commit. After EVERY small, self-contained change:
1. Run `gofmt -w .` and `CGO_ENABLED=0 go build ./...`.
2. Stage ONLY the files for that single logical unit (`git add <file>`).
3. Commit immediately using Conventional Commits (`feat(pool): ...`, `test(sandbox): ...`, `docs(swarm): ...`).
4. Split every feature across separate sequential commits in this exact order:
   - Commit A: Domain types & `interface.go` contract
   - Commit B: Private `impl_*.go` implementation
   - Commit C: CLI / `main.go` wiring
   - Commit D: Unit tests (`*_test.go`)
5. Target **25–40+ granular atomic commits** across Pass 1 and Pass 2 rather than large monolithic commits.

## Current Status
- **Pass 1 (contracts & wiring): done.** Module `github.com/koryei/atrui`. Every `internal/` package has an `interface.go`; `atrui init|start|status|seats` work.
- **Pass 2 (real implementations): done** (merged to `main`). `CGO_ENABLED=0 go test ./...`, `go vet` and gofmt are clean; the binary cross-compiles to linux/amd64, darwin/arm64 and windows/amd64. Private files are named `impl_*.go`.
  - `pool`: SQLite (`modernc.org/sqlite`) keeps seat states, the rolling 5-hour usage window and cooldowns across restarts, in `.atrui/pool.db`. `HotSwap` rests a rate-limited seat and hands over a replacement (reserve seats as fallback) in about 10 ms.
  - `sandbox`: one `git worktree` plus branch `atrui/<ticket>` per ticket, file-scope locks, removed on exit (`DestroyAll`).
  - `harness`: headless Codex (`codex exec`, per-seat `CODEX_HOME`, model and reasoning flags) and Claude (`claude -p`), with 429 detection and `Retry-After` parsing.
  - `blackboard`: `TASKS.jsonl` is re-read on every operation and written atomically. A ticket is merged by: commit, rebase onto main, run its `acceptance_cmd`, then `merge --ff-only`. Work that fails its gate never reaches main, so this replaces a literal "auto-revert". `RevertCommit` exists for undoing an already-merged commit.
  - `notify`: Discord and Telegram (two-way replies), plus a console notifier.
  - `web`: dark single-page dashboard on :3000, refreshed every 2 s with live timers.
  - `cmd/atrui`: the work loop (`orchestrator*.go`). A worker claims a ticket and a seat in one step, runs the agent in a worktree, and merges. On a 429 the seat rests and the ticket continues on another seat without losing an attempt. After 3 failed attempts the ticket is blocked and a human is alerted; a reply containing "retry" requeues it with fresh attempts. When every ticket is done a milestone alert is sent. Ctrl-C puts running tickets back on the queue and removes their worktrees.
- **Pass 3 (polish, docs, release prep): done.** Strict `.gitignore` (`profiles/`, `*.db`, `*.db-wal`, `*.db-shm`, `worktrees/`, `bin/`, `.env`), MIT `LICENSE`, a full `README.md`, and `atrui seats login <seat-id>` (creates the seat's 0700 login folder and runs `codex login` / `claude auth login` inside it). Cross-compiles for linux/amd64, darwin/arm64 and windows/amd64 with `CGO_ENABLED=0`; `CGO_ENABLED=0 go test -race ./...` passes. Remote: `origin` = `https://github.com/koryei/Atrui.git` (public). `main` exists there; the old `feat/pass1-contracts` branch is still on the remote.
- **Pass 4 (waterfall router, budget guard, API adapters): done, in PR** from `feat/pass4-waterfall-budget` into `main`.
  - `pool`: API accounts (`accounts:` in `seats.yaml`) with `tier1_particle` / `tier2_openai` (Go names `TierVolume` / `TierBrain`), `priority` then round-robin, `max_concurrent`, per-account and per-tier `daily_budget_usd`, `total_budget_usd`, a `global_daily_budget_usd` and a `global_sleep_fraction`. `Router` (`AcquireAccount`, `FailoverAccount`, ...) and `Ledger` (`Reserve` then `Settle`) live in the same registry. Money is whole micro-dollars rounded up; budget days are UTC; ceilings hold on worst-case reservations at the configured prices. A 429 parks an account (cooldown); a budget refusal pauses it until the next UTC midnight. Routing rule: orchestrator tickets and tickets with `Attempts >= 1` use the brain tier and never fall back to the cheap tier.
  - `harness`: `AgentGateway` (a dependency-free OpenAI-compatible tool-calling loop with `list_files`, `read_file`, `write_file` (scope-limited), `run_check`; breaker 15 turns / $1.00 per run; under 8k context tokens per request) and `AgentOpenCode`. The `Meter` interface keeps harness independent of pool; `cmd/atrui/accounts.go` connects them.
  - `blackboard`: `RunnableTickets()`; the work loop uses it to skip a ticket whose tier has no free account.
  - `notify`: `KindRunaway` (informational alert when the breaker stops a run).
  - `cmd/atrui`: account mode (`orchestrator_accounts.go`) turns on when the roster has accounts; it replaces seat mode. `.env` is loaded by `atrui start` (`dotenv.go`); `checkAccountsReady` lists missing keys at startup; `--workers` defaults to the number of account slots (12 in the shipped roster).
  - `web`/dashboard: accounts table, money left today, burn per day, days left, tier routing and active routes.
  - Config: `swarm/seats.yaml` and `.env.example` (the Pass 4 roster used vibe_1 plus 3 AgentRun accounts; Pass 5 replaced it).
- **Pass 5 (10 accounts, 60-day calibration): done, merged as PR #2** from `feat/pass5-10acct-60day` into `main` (Pass 4 was merged as PR #1; `main` is now the GitHub default branch and the old `feat/pass1-contracts` branch is deleted).
  - Roster: `vibe_1` is gone. `agentrun_1..10` share `AGENTRUN_BASE_URL` with keys `AGENTRUN_KEY_1..10`; tiers are `tier1_particle` (`particle-1`, $1.00/day per account) and `tier2_openai` (`gpt-6.2-sol` for 1-5, `gpt-6.2-astra` for 6-10, $5.00/day per account); $6.00/day and $600 per account; `global_daily_budget_usd` $60.00 with `global_sleep_fraction` 0.95 ($57.00: every account sleeps until midnight UTC). The $6,000 grant is the sum of the per-account totals; the daily caps only use $5,400 of it over 90 days.
  - `pool`: per-tier daily caps are enforced in the ledger (scope `tier`); a budget refusal parks only the tier it happened on; the global sleep line is checked before the hard global cap (scope `sleep`) and the router hands out nothing while asleep.
  - `harness`: breaker is 15 turns / $1.00; the answer limit is sent as `max_completion_tokens` and falls back once to `max_tokens` (remembered per server address); `Gate` limits parallel test runs in `run_check`.
  - `blackboard`: `MergeRequest.TestGate` makes the acceptance run wait for a test place.
  - `cmd/atrui`: default workers = one per account slot, at most 24 (`defaultMaxWorkers`); `--max-concurrent-tests` (default 4) sizes the shared `testGate`; `atrui init` now copies `swarm/TASKS.example.jsonl` (3 generic tickets), while `swarm/TASKS.jsonl` is Atrui's own 15-ticket v1.0 board (status line, budget resume timer, `atrui accounts`, per-ticket cap, sleep alert, Groundbox sandbox in four steps, auto-push, end-to-end test).
  - Known: `max_concurrent_tests` is a flag, not a `seats.yaml` key. Codex/Claude seat runs are not gated. (Superseded by Pass 6: the prices and model ids are now AgentRun's own list.)
- **Pass 6 (native AgentRun Cloud adapter): done, merged as PR #3** from `feat/pass6-agentrun-adapter` into `main`. Written after reading the real `Parcha-ai/agentrun` source (API contract table in `PLAN.md`). AgentRun is an agent platform, not a chat server, so Pass 4/5's assumption that `AGENTRUN_BASE_URL` was an OpenAI-style endpoint was wrong for it; `openai_compatible` stays for real chat servers.
  - `pool`: `provider_type: agentrun` beside `openai_compatible`; `Ledger.ReserveRun(account, ticket, tier, want, least)` grants up to `want` or whatever room the ceilings leave (never below `least`), `Reservation.SettleUSD` books the exact dollar cost AgentRun reports; `run_cap_usd` per tier is the cap each run asks for, so several runs can share one small daily tier budget. The ceiling check is one ordered list shared by `Reserve` and `ReserveRun`.
  - `harness`: `AgentAgentRun`, `RunMeter` / `RunReservation`; `impl_agentrun_client.go` (REST client: bearer key only to its own origin, no redirects, error envelope, 429/402 classification), `impl_agentrun_sync.go` (files up: the ticket's in-scope files plus a read-only `ATRUI_CONTEXT.md`, secret-looking files never sent; files back: only inside `file_scope`, through the toolbox path checks), `impl_agentrun.go` (reserve cap, create agent once per account and model, upload, start run with `max_cost_usd` = granted cap, poll, bring files back, settle). An unknown `cost.usd` is booked at the full cap, never as zero. A run parked at its cap is cancelled and reported as `Tripped: "cost"`.
  - Also landed: `cmd/atrui` wiring (`ledgerRunMeter`, the agent is chosen by provider type), the `swarm/seats.yaml` and `.env.example` switch to `provider_type: agentrun` with real model ids and prices, `internal/harness/agentrun_test.go` plus a fake AgentRun server, and an end-to-end test that a 429 hands the ticket to the next account in under a second. `CGO_ENABLED=0 go test -race ./...`, `go vet` and gofmt are clean; cross-compiles for the three targets.
  - Also fixed: two `blackboard` tests failed about half the time on temp-folder clean-up because git's background upkeep wrote into `.git`; test repos now set `gc.auto=0` and `maintenance.auto=false`.
  - Needs one live call with a real key: whether the hosted API accepts `definition.model` (its frozen contract has no such field, the open-source server does); whether `cost.tokens.input` includes cached tokens. The `bash` tool is deliberately not given to the agent, so the local `acceptance_cmd` is the only test run. Only the dollar cap is enforced remotely, not the turn limit.
- **Ticket fields:** the gate is `acceptance_cmd` and the allowed files are `file_scope` (not `test_cmd` / `files_scope`).
- **Run it:** `atrui init`, edit `swarm/seats.yaml`, log in once per seat, then `atrui start` in a git repository on branch `main` (with API accounts: copy `.env.example` to `.env` instead of logging in; `--workers N`, `--once`, `--codex-model`, `--codex-reasoning`, `--claude-model`). Notifier settings come from `ATRUI_NOTIFY_PROVIDER`, `ATRUI_WEBHOOK_URL`, `ATRUI_BOT_TOKEN`, `ATRUI_CHAT_ID`.
- **Known gaps:** not yet run against a real Codex/Claude CLI, a real API account or real Discord/Telegram (only fakes and a stand-in `codex` script). The breaker's limits are per attempt (shared across account switches), not per ticket across attempts. The Claude flags and Codex's reasoning config key are unconfirmed. `swarm/TASKS.jsonl` is rewritten while running, so it shows as modified in git. A misconfigured seat (missing login folder) fails the ticket like any other error instead of resting the seat.
- **Wiring lives in `cmd/atrui/app.go`**; `main.go` only dispatches subcommands.
- **Decision:** packages never import each other's internals. The one allowed cross-package call is `blackboard` using `sandbox.ScopesOverlap`, so tickets and sandboxes agree on what a file-scope collision is.
- **Decision:** account keys, addresses and model ids live only in the environment (`.env`, git-ignored); `seats.yaml` references them as `${NAME}`.
- **Decision:** accounts take priority over CLI seats; a retried ticket never drops back to the cheap tier.
- **Decision:** seat logins live in per-seat home folders (`CODEX_HOME` / `CLAUDE_CONFIG_DIR`); `seats.yaml` holds no credentials. Webhook URLs come from `ATRUI_WEBHOOK_URL`, never from a committed file.
- **Decision:** an AgentRun run's money is reserved up front as the run's own spending cap and replaced by the real reported cost afterwards (never by a guess below it); the acceptance command always runs locally, and only files inside the ticket's `file_scope` are ever copied back from AgentRun.
- **Decision:** project text files of the ticket's worktree are sent to AgentRun (hidden, binary, secret-named and secret-looking files are not). This is stated in the README.
