# Atrui — Project & Architecture Rules

## Overview
Atrui is a fast, single-binary open-source CLI and daemon written in **Go** that pools multiple AI subscription seats and API accounts to plan goals, run autonomous coding agents in isolated git worktrees, verify tests, and commit passing work.

## Non-Negotiable Technical Constraints
- **Pure Go (`CGO_ENABLED=0`)**: Never use CGO dependencies (e.g., NO `mattn/go-sqlite3`). Use `modernc.org/sqlite` for SQLite and Go standard library `net/http` for the `:28784` web console. Every build must cross-compile cleanly to `linux/amd64`, `darwin/arm64`, and `windows/amd64`.
- **Lean Embedded Console**: No user-account multi-tenancy or heavy frontend frameworks. Keep the `:28784` web console as embedded vanilla HTML/ES-modules (`//go:embed`).
- **Deep Black-Box Modules**: Every package under `internal/` must expose a minimal `interface.go` (its "USB port") and hide all implementation details in private `impl_*.go` files (never a leading underscore: the Go toolchain silently ignores files starting with `_`). Packages must never import another package's private logic—only its exported interfaces/types.

## Package Boundaries (`internal/`)
- `internal/pool`: Seat registry (`seats.yaml`), API account waterfall router, 5-hour rolling usage tracking, `429` cooldowns, and micro-dollar ledger with reservations/settlement.
- `internal/sandbox`: Isolated execution environments behind `Environment` (`impl_worktree.go` for local `git worktree` + file-scope locks).
- `internal/harness`: Pluggable agent runners: headless CLI (`codex`, `claude`), `AgentGateway` (OpenAI-compatible tool-calling loop), and `AgentAgentRun` (hosted AgentRun Cloud with redaction and async settlement).
- `internal/blackboard`: Atomic ticket queue (`TASKS.jsonl`), `SPEC.md` reader, file-scope collision checker, failure classifier, acceptance gate, and fast-forward merge / `git revert` handler.
- `internal/notify`: Discord/Telegram webhook notifier for `ASK_HUMAN` triggers and the Discord activity card sink.
- `internal/web`: The `:28784` web console: embedded `static/` ES modules, JSON/SSE API, passcode gate, and invite/role checks.
- `internal/bus`, `internal/contract`, `internal/kpi`, `internal/profile`, `internal/lessons`, `internal/projects`: Event bus + SQLite log + Unix socket IPC, contract cache, 24h scorecard/timeline, project profiles, learned failure lessons, and multi-project registry.
- `internal/connect`, `internal/chat`, `internal/share`, `internal/relay`, `internal/tui`, `internal/update`: Provider setup/validation, prompt-bar conversation router, invite tokens, WebSocket reverse tunnel, terminal workspace (`bubbletea`), and checksum-verified self-updater.

## Coding & Verification Standards
- Keep functions short, idiomatic, and concurrency-safe (`sync.Mutex` / channels).
- Run `gofmt -w . && go vet ./... && CGO_ENABLED=0 go test -race ./...` before wrapping up changes.
- Commit in small, atomic, single-concern commits (`feat(pool): ...`, `fix(harness): ...`).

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

## Merge Authorization (standing, from the owner)
The owner has given standing permission: Claude may merge Atrui pull requests into `main` on its own once `go vet ./...` and `CGO_ENABLED=0 go test -race ./...` are clean, without asking each time. Everything else in the global rules still applies (never push or commit directly to `main`, never force-push, ask before destructive commands).

## Key Conventions & Decisions
- **Ticket fields:** the gate is `acceptance_cmd` and allowed files are `file_scope` (not `test_cmd` / `files_scope`).
- **Wiring:** `cmd/atrui/app.go` wires packages together; `main.go` only dispatches subcommands.
- **Cross-package boundary:** packages never import each other's internals. The one allowed cross-package call is `blackboard` using `sandbox.ScopesOverlap`.
- **Credentials:** account keys, endpoints, model IDs, and webhook URLs live in `.env` (git-ignored) and are referenced via `${NAME}` in `seats.yaml`. Seat logins live in per-seat folders (`CODEX_HOME` / `CLAUDE_CONFIG_DIR`).
- **Budget & safety:** accounts take priority over CLI seats; retried tickets never drop back to a cheaper tier. AgentRun runs reserve `max_cost_usd` up front, settle asynchronously to real cost, run `acceptance_cmd` locally, copy back only `file_scope` files, and redact secret-like values (`[REDACTED-n]`) before upload.
- **Bedrock:** `provider_type: bedrock` accounts name an AWS credential with `api_key_env` (access key id), `secret_key_env` and `session_token_env`; a lone key is used as a bearer token. `internal/aws` signs requests (SigV4) and `harness.AgentBedrock` speaks Bedrock's Converse API on the shared agent loop. `atrui connect` offers it.
- **Asset sync:** shared brand assets and the relay home page are synced from `site/` and `relay-worker/src/home.js` via `scripts/sync-assets.sh`.
- **History:** Passes 1–14 changelog, smoke-test logs, and release history live in [`docs/HISTORY.md`](docs/HISTORY.md).
