# Atrui plan

## Pass 1 - Contracts & wiring (done)
Public contract (`interface.go`) and a lightweight stub (`impl_*.go`) for each of the six packages, the `atrui` CLI (`init`, `start`, `status`, `seats`), the example 20-seat roster in `swarm/seats.yaml` and five starter tickets in `swarm/TASKS.jsonl`.

## Pass 2 - Make it real (next)
1. `pool`: persist the 5-hour usage window and cooldown timers across restarts (ticket T-001).
2. `sandbox`: back environments with real `git worktree` branches (T-002).
3. `harness`: run the Codex and Claude CLIs for real, with timeouts, streaming output and 429 detection (T-003).
4. `blackboard`: test gate, fast-forward merge, `git revert` and `git log` history (T-005, after T-002).
5. `notify`: Discord and Telegram webhooks with two-way replies.
6. `cmd/atrui`: the orchestration loop. For each runnable ticket: acquire a seat, create a sandbox, run the agent, then merge on success. On a 429, cool the seat down and retry elsewhere. After three failures, call `AlertHuman`.
7. `web`: dashboard polish (T-004).

## Rules of the road
- Pure Go, `CGO_ENABLED=0`; must cross-compile to linux/amd64, darwin/arm64, windows/amd64.
- Atomic commits in the order: contract, implementation, wiring, tests (see CLAUDE.md).
