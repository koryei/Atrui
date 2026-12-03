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

## Pass 4 - Next
- Create `main` on GitHub (the repo is empty) and open a PR from `feat/pass1-contracts`.
- Try it for real: one seat with a real Codex login, then a real Telegram or Discord chat.
- Confirm the Claude CLI flags and Codex's reasoning config key.
- Replace the stale starter tickets with real ones; consider a seat-level "cooldown on a missing login" instead of burning ticket attempts.
- Push the branch (needs a remote) and open a PR.
- Later: `boat.dev` VM sandboxes behind the existing `sandbox.Environment` interface.

## Rules of the road
- Pure Go, `CGO_ENABLED=0`; must cross-compile to linux/amd64, darwin/arm64, windows/amd64.
- Atomic commits in the order: contract, implementation, wiring, tests (see CLAUDE.md).
