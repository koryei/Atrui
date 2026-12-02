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
- **Pass 1 (contracts & wiring): done.** Module `github.com/koryei/atrui`. All six `internal/` packages have an `interface.go` plus lightweight `impl_*.go` stubs. `atrui init|start|status|seats` work end to end. `CGO_ENABLED=0 go build ./...` and `go test ./...` pass.
- **Not built yet (Pass 2):** the loop that hands tickets to agents; real `git worktree` sandboxes; real Codex/Claude process execution; test gate, fast-forward merge and `git revert`; Discord/Telegram notifiers; persisting pool usage and cooldowns.
- **Wiring lives in `cmd/atrui/app.go`**; `main.go` only dispatches subcommands.
- **Decision:** packages never import each other's internals. The one allowed cross-package call is `blackboard` using `sandbox.ScopesOverlap`, so tickets and sandboxes agree on what a file-scope collision is.
- **Decision:** seat logins live in per-seat home folders (`CODEX_HOME` / `CLAUDE_CONFIG_DIR`); `seats.yaml` holds no credentials. Webhook URLs come from `ATRUI_WEBHOOK_URL`, never from a committed file.
