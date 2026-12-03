# Atrui plan

## Pass 1 - Contracts & wiring (done)
Public contract (`interface.go`) and a lightweight stub (`impl_*.go`) for each of the six packages, the `atrui` CLI (`init`, `start`, `status`, `seats`), the example 20-seat roster in `swarm/seats.yaml` and five starter tickets in `swarm/TASKS.jsonl`.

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

## Pass 4 - Waterfall router, budget guard, API adapters (done, in review)
Branch `feat/pass4-waterfall-budget` (PR into `main`; `main` now exists on GitHub).
1. `pool`: API accounts (`vibe_1`, `agentrun_1..3`) with tiers (`tier1_volume`, `tier2_brain`), waterfall routing (priority, then round-robin), 429 cooldown and budget pause with failover to the next account of the same tier.
2. `pool` ledger: exact tokens and micro-dollar cost per request in SQLite; reserve-then-settle so daily, total and global ceilings can never be passed.
3. `harness`: a dependency-free OpenAI-compatible agent loop (`gateway`) and an OpenCode runner. Safety breaker: 12 turns / $0.35 per run, under 8k context tokens per request.
4. `notify`: a `runaway_run` alert (informational).
5. `blackboard`: `RunnableTickets()` so a stalled brain-tier ticket cannot block cheap ones.
6. `cmd/atrui`: account mode in the work loop, `.env` loading, startup check of keys, `--workers` sized from the roster (12 slots).
7. `web`: accounts table, money left today, burn rate, tier routing and active routes.
8. Config: `swarm/seats.yaml` accounts section, `.env.example`.

## Next
- Confirm the placeholder prices, model ids and total budgets against the providers' real price lists.
- Try it for real: one API account with a real key, one seat with a real Codex login, then a real Telegram or Discord chat.
- Confirm the Claude CLI flags, Codex's reasoning config key, and whether providers want `max_tokens` or `max_completion_tokens`.
- Replace the stale starter tickets in `swarm/TASKS.jsonl` with real ones; consider a seat-level "cooldown on a missing login" instead of burning ticket attempts.
- Consider a per-ticket (across attempts) spending cap, and showing when a budget-paused account resumes on the dashboard.
- Later: `boat.dev` VM sandboxes behind the existing `sandbox.Environment` interface.

## Rules of the road
- Pure Go, `CGO_ENABLED=0`; must cross-compile to linux/amd64, darwin/arm64, windows/amd64.
- Atomic commits in the order: contract, implementation, wiring, tests (see CLAUDE.md).
