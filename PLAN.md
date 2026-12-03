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

## Pass 6 - Native AgentRun Cloud adapter (in progress)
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
Done on the branch: provider type, dollar-based ledger (`ReserveRun` / `SettleUSD`), per-tier `run_cap_usd`, the harness contract, REST client, file sync, adapter, dispatcher registration.
Being finished by a cloud session: `cmd/atrui` wiring, roster and `.env.example` switch (real model ids and prices), the adapter and end-to-end tests, final verification and merge.

### Design
- `provider_type: agentrun` beside `openai_compatible`; `Adapter` named `agentrun` in `internal/harness`.
- Agent per account and model, created once (id derived from a hash of its definition, so a restart reuses it).
- The ledger reserves the run's `max_cost_usd` up front and settles the real `cost.usd` (new dollar-based
  `ReserveRun` / `SettleUSD`); an unknown cost is booked at the reserved worst case.
- Files: the ticket's in-scope files and one small context bundle go up; only files inside `file_scope` come back.
  The local `acceptance_cmd` stays the real gate.
- 429 and budget errors return at once (no waiting), so the pool rotates accounts in well under a second.

## Next
- Run the v1.0 board: `cp .env.example .env`, fill in the keys, `atrui start`.
- Confirm the prices and model ids in `swarm/seats.yaml` against your own AgentRun price list before the first long run (they are AgentRun's list as read on 2026-12-02).
- First live AgentRun run: one small ticket on one account, to settle whether the hosted API accepts a model on an agent and how it counts cached tokens.
- Try it for real: one API account with a real key, one seat with a real Codex login, then a real Telegram or Discord chat.
- Confirm the Claude CLI flags and Codex's reasoning config key.
- Consider `max_concurrent_tests` as a `seats.yaml` setting, and gating the Codex/Claude seat runs too.
- Consider a seat-level "cooldown on a missing login" instead of burning ticket attempts.
- Later: `boat.dev` VM sandboxes (tickets T-009 to T-012 start this).

## Rules of the road
- Pure Go, `CGO_ENABLED=0`; must cross-compile to linux/amd64, darwin/arm64, windows/amd64.
- Atomic commits in the order: contract, implementation, wiring, tests (see CLAUDE.md).
