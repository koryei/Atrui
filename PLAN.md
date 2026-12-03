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

## Pass 5 - 10 accounts, $60/day, burst workers (done, in review)
Branch `feat/pass5-10acct-60day`.
1. Roster: `vibe_1` removed; `agentrun_1..10` with `tier1_particle` $1/day and `tier2_openai` $5/day per account, $60/day global, sleep at 95% ($57) until midnight UTC.
2. `pool`: per-tier daily caps, tier-aware pausing, global sleep line.
3. 24 workers by default, 4 parallel test runs (`testGate`, `--max-concurrent-tests`), breaker 15 turns / $1.00.
4. `harness`: `max_completion_tokens` with automatic fallback to `max_tokens`.
5. `swarm/TASKS.jsonl` is now Atrui's own 15-ticket v1.0 plan; `atrui init` copies `swarm/TASKS.example.jsonl` instead.

## Next
- Run the v1.0 board: `cp .env.example .env`, fill in the keys, `atrui start`.
- Confirm the placeholder prices and model ids against the provider's price list before the first long run.
- Try it for real: one API account with a real key, one seat with a real Codex login, then a real Telegram or Discord chat.
- Confirm the Claude CLI flags and Codex's reasoning config key.
- Consider `max_concurrent_tests` as a `seats.yaml` setting, and gating the Codex/Claude seat runs too.
- Consider a seat-level "cooldown on a missing login" instead of burning ticket attempts.
- Later: `boat.dev` VM sandboxes (tickets T-009 to T-012 start this).

## Rules of the road
- Pure Go, `CGO_ENABLED=0`; must cross-compile to linux/amd64, darwin/arm64, windows/amd64.
- Atomic commits in the order: contract, implementation, wiring, tests (see CLAUDE.md).
