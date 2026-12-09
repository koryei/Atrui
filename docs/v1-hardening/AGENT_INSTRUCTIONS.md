# Agent Dispatch Instructions — Atrui v1.0 Hardening (Batches 1–4)

Read this file together with `docs/v1-hardening/CHECKLIST.md` before writing a single line of code.

---

## 1. Non-Negotiable Rules for Every Dispatched Agent

1. **Source of truth:** Your exact scope is your assigned batch in `docs/v1-hardening/CHECKLIST.md`. Do **not** implement anything from the Separate v1.0 Feature Backlog, and do **not** touch files outside your batch's scope unless required to fix a direct compile/test break caused by your batch.
2. **Pure Go (`CGO_ENABLED=0`) & Deep Black-Box Modules:**
   - Zero new CGO dependencies. Every build must cross-compile cleanly to `linux/amd64`, `darwin/arm64`, and `windows/amd64`.
   - Keep `internal/<pkg>/interface.go` minimal and hide implementation details in `impl_*.go` (never a leading `_`). Never import another package's unexported internals.
3. **Branching & Isolation:**
   - Always branch from up-to-date `origin/main` in an isolated git worktree (`git fetch origin && git checkout -b <batch-branch> origin/main`).
   - Never push or commit directly to `main`. Never force-push. Never bypass hooks (`--no-verify`).
4. **Strict Atomic Commit Protocol (MANDATORY):**
   - Split every logical fix across sequential single-concern commits in this order:
     1. Domain types & `interface.go` contract
     2. Private `impl_*.go` implementation
     3. `cmd/atrui` wiring
     4. Unit / `-race` tests (`*_test.go`)
   - Before **every** commit, run:
     ```sh
     gofmt -w . && go vet ./... && CGO_ENABLED=0 go test -race ./...
     ```
   - Use Conventional Commits (`fix(web): ...`, `fix(harness): ...`, `test(pool): ...`, `chore(tui): ...`).
5. **Final PR Verification Gate (before opening/handing back your PR):**
   Run all of these and report the exact results:
   ```sh
   gofmt -l .
   go vet ./...
   CGO_ENABLED=0 go test -race ./...
   CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build ./cmd/atrui
   CGO_ENABLED=0 GOOS=darwin GOARCH=arm64 go build ./cmd/atrui
   CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build ./cmd/atrui
   ```
   (Delete any temporary build artifacts created during the cross-compile check before finishing.)
6. **Check off your batch in `docs/v1-hardening/CHECKLIST.md`** in the final commit of your PR.

---

## 2. Parallel Execution & Shared-File Conflict Matrix

All 4 batches can be worked on in parallel in separate git worktrees, **provided PRs are merged strictly in order: Batch 1 → Batch 2 → Batch 3 → Batch 4**, with each subsequent branch rebased onto `origin/main` right before merge.

A few files appear in two batches. Follow these boundaries so rebases stay trivial:

| Shared File | First Owner | Second Owner | Boundary Rule |
|---|---|---|---|
| `internal/blackboard/impl_store.go` | Batch 1 (`validateTickets`) | Batch 2 (`tmp.Sync()`) | Batch 1 edits validation only; Batch 2 edits atomic write only. |
| `internal/bus/impl_bus.go` | Batch 1 (`0o700`/`0o600` perms) | Batch 2 (`SetMaxOpenConns(1)`) | Separate lines in `Open()`. |
| `internal/lessons/impl_store.go` | Batch 1 (`0o700` dir) | Batch 2 (`tmp.Sync()`) | Separate lines in save path. |
| `cmd/atrui/stage_verify.go` | Batch 1 (scrubbed env) | Batch 2 (`verifyDirMu`) | Batch 1 edits `cmd.Env`; Batch 2 wraps `fullSuiteAt` with mutex. |
| `cmd/atrui/goal_qa.go` | Batch 1 (`-e` in `git grep`) | Batch 2 (`verifyDirMu`) | Separate functions. |
| `cmd/atrui/attach.go` & `cmd/atrui/daemon_screen.go` | Batch 1 (split `control.sock`) | Batch 3 (`socketSource` parity) | Batch 1 changes socket path/registration; Batch 3 adds `Rollbacker`/`Preferencer`/`ShipGoal` methods. |
| `cmd/atrui/goal_loop.go` | Batch 2 (`makePreview`, `retryAt`) | Batch 3 (auto-detect default branch) | Separate functions. |
| `cmd/atrui/fleet.go` | Batch 2 (track `srv.Serve`) | Batch 4 (remove `Groundbox` & `PORTFOLIO.md`) | Batch 2 touches `srv.Serve` lifecycle only; Batch 4 deletes `Groundbox` & `writePortfoliosOnMilestone`. |
| `cmd/atrui/orchestrator_pass7.go` | Batch 1 (scrubbed env) | Batch 4 (remove `Groundbox`) | Separate fields/lines. |
| `internal/harness/impl_dispatch.go` | Batch 3 (add `ProviderAnthropic`) | Batch 4 (delete `AgentOpenCode`) | Separate `switch` cases. |
| `internal/web/impl_server.go` | Batch 1 (localhost bind, headers, logout CSRF) | Batch 4 (delete `/api/v1/remy/*`) | Batch 1 edits `listenNearDefault`/middleware/logout; Batch 4 removes Remy routes. |

**Rule of thumb:** Never reformat, reorder, or refactor unrelated functions in any shared file above. Keep diffs surgical.

---

## 3. Standard Agent Handoff Format

When an agent finishes its batch, its final report must include:
1. Branch name, PR URL, and head SHA.
2. Exact checklist items completed (and any item blocked/deferred with reason).
3. Exact validation output (`gofmt -l .`, `go vet ./...`, `CGO_ENABLED=0 go test -race ./...` package count/pass status, 3-target cross-compile status).
4. Any new config/env fields introduced (e.g., `AllowedUserIDs`, `control.sock`) and whether `docs/ADVANCED.md` or `.env.example` needs a note.
5. Explicit list of what still requires the Live Verification Gate (never claim live behavior is verified from unit tests).

---

## 4. Copy-Paste Dispatch Prompts (One Per Agent)

### Agent 1 Prompt — Batch 1: Critical Security
```text
You are assigned Batch 1 (Critical Security) of the Atrui v1.0 Hardening plan.

Read these two files first:
- docs/v1-hardening/AGENT_INSTRUCTIONS.md
- docs/v1-hardening/CHECKLIST.md (section "Batch 1: Critical Security", items 1A through 1E)

Branch: create `fix/v1-batch1-security` from `origin/main` in an isolated worktree.

Scope & priorities (execute strictly in order 1A -> 1B -> 1C -> 1D -> 1E):
- 1A: Strict FileScope allowlist validation + POSIX single-quoting for `{files}` in quickgate/ask/rust/blackboard.
- 1B: Stop leaking `.env` API keys and webhook secrets into all child subprocesses (scrubbed env across harness, blackboard, sandbox, baseline, stage_verify, preview, pass7).
- 1C: Fix collaborator-to-owner escalation (`@.atrui/passcode`, `@.atrui/session.key`, symlink bypass in `references.go`), fix dangling symlink write escape (`insideRoot` / `fetchOne` via `os.OpenRoot` or per-segment `os.Lstat`), make path guards case-insensitive, block `.atrui`/`.git`/`.env*`/`.gitmodules`/escaping symlinks on merge, disable git hooks (`-c core.hooksPath=/dev/null`).
- 1D: Split `agent.sock` from `control.sock` so agents cannot call `screen.submit`; harden socket creation/peer UID/concurrency/read caps; standardize `.atrui` dirs to `0o700` and SQLite files to `0o600`.
- 1E: Bind default web server to `127.0.0.1`, add clickjacking/nosniff headers, require `sameOriginJSON` on `/api/logout`, fix broken passcode exponential backoff (`rec.failures` reset bug) + relay lockout DoS, restrict `SetBudget`/`ShipGoal`/`RollbackGoal`/`Recover` to owner, add `Secure` cookies/HSTS on relay, guard AgentRun `Upload.URL` against SSRF + disable gateway redirects, expand `impl_redact.go` + scrub `AlertHuman`, add Discord/Telegram `AllowedUserIDs`, harden updater/install.sh HTTPS redirects + size cap, harden `project_clone.go`, `uninstall --purge`, `setEnv`, and CLI/git `--` separators.

Constraints:
- Do NOT touch Batch 2, 3, 4, or Backlog items. Respect the shared-file boundaries in AGENT_INSTRUCTIONS.md.
- Follow the Strict Atomic Commit Protocol (interface -> impl -> wiring -> tests) and run `gofmt -w . && go vet ./... && CGO_ENABLED=0 go test -race ./...` before every commit.
- Check off Batch 1 in `docs/v1-hardening/CHECKLIST.md`, run the 3-target cross-compile check, push the branch, open a PR targeting `main`, and report back using the Standard Agent Handoff Format.
```

### Agent 2 Prompt — Batch 2: Concurrency & Shutdown Bugs
```text
You are assigned Batch 2 (Concurrency & Shutdown Bugs) of the Atrui v1.0 Hardening plan.

Read these two files first:
- docs/v1-hardening/AGENT_INSTRUCTIONS.md
- docs/v1-hardening/CHECKLIST.md (section "Batch 2: Concurrency & Shutdown Bugs", items 2A through 2D)

Branch: create `fix/v1-batch2-concurrency` from `origin/main` in an isolated worktree.

Scope & priorities (execute strictly in order 2A -> 2B -> 2C -> 2D):
- 2A: Add `verifyDirMu sync.Mutex` on `orchestrator` and serialize `.atrui/verify` checkout/setup/build/test across both `cmd/atrui/stage_verify.go` (`fullSuiteAt`) and `cmd/atrui/goal_qa.go` (`runQAChecks`), with a `-race` concurrency test.
- 2B: Fix shutdown ordering (`o.background.Wait()` MUST complete before `o.env.DestroyAll(cleanup)`), track `makePreview` under `o.background` with cancellable ctx, bind `timelineRecorder` and `f.ipc.Run` to `runCtx` and join them before closing DBs/bus in `fleet_serve.go`, join `charges.run` before `charges.settleAll`, and track `srv.Serve` in `fleet.go`.
- 2C: Set `db.SetMaxOpenConns(1)` for on-disk `bus.db` and `timeline.db`; switch `pool` ledger writes to `BEGIN IMMEDIATE`; move `r.finish()` AFTER successful `db.Exec` in `Settle`/`SettleUSD`/`Park`; wrap `spendByAccount` + `addTierSpending` in one read transaction.
- 2D: Canonicalize `goalLogs` paths with `filepath.Abs`, lock `updateMu` in `append()`, compact `goals.jsonl` atomically with `tmp.Sync()`; add `tmp.Sync()` to `blackboard` and `lessons` atomic writes; bound/evict `chargeReconciler.warned`, `goalLoopState.retryAt`, `timeline.sizes`, and fix `swarm.dropOldestEnded()` fallback when `EventAgentFinished` is dropped.

Constraints:
- Do NOT touch Batch 1, 3, 4, or Backlog items. Respect the shared-file boundaries in AGENT_INSTRUCTIONS.md so rebasing onto Batch 1 is clean.
- Follow the Strict Atomic Commit Protocol and run `gofmt -w . && go vet ./... && CGO_ENABLED=0 go test -race ./...` before every commit.
- Check off Batch 2 in `docs/v1-hardening/CHECKLIST.md`, run the 3-target cross-compile check, push the branch, open a PR targeting `main`, and report back using the Standard Agent Handoff Format.
```

### Agent 3 Prompt — Batch 3: Broken Day-1 Paths
```text
You are assigned Batch 3 (Broken Day-1 Paths) of the Atrui v1.0 Hardening plan.

Read these two files first:
- docs/v1-hardening/AGENT_INSTRUCTIONS.md
- docs/v1-hardening/CHECKLIST.md (section "Batch 3: Broken Day-1 Paths", items 3A through 3E)

Branch: create `fix/v1-batch3-day1-paths` from `origin/main` in an isolated worktree.

Scope & priorities (execute strictly in order 3A -> 3B -> 3C -> 3D -> 3E):
- 3A: Fix direct Anthropic API keys: add `pool.ProviderAnthropic`, implement native `internal/harness/impl_anthropic.go` (`/v1/messages`, `x-api-key`, `anthropic-version`, tool loop + `Ask`, no redirects, error scrubbing), wire dispatch/orchestrator, replace fake `claude-sonnet-5-5` in `internal/connect` with a real current Anthropic model ID, and save as `ProviderAnthropic`.
- 3B: Fix local Ollama / keyless loopback gateways: allow empty API key on `localhost`/`127.0.0.1`/`::1` in `impl_validate.go`, stop skipping keyless loopback accounts in `cmd/atrui/accounts.go`, and omit `Authorization: Bearer` when key is empty in `impl_gateway_http.go`.
- 3C: Fix `atrui doctor` (remove hardcoded `Model: "particle"`, test each configured account on its own model, validate OpenAI/Anthropic/Mistral/Gateway keys in Step 1) and update `atrui status` to show API accounts and open goals.
- 3D: Fix AgentRun casual chat hold/latency in `cmd/atrui/chat_asker.go` and `internal/chat/impl_router.go` so casual status/steering questions prefer OpenAI/Anthropic or deterministic `rulesReply` and never park a `$1.00` AgentRun hold.
- 3E: Auto-detect default git branch instead of hardcoding `main` in `orchestrator_stage.go` and `goal_loop.go`; replace Go-only PR body text with the project's actual acceptance command; wait for `checkBaseline` before billing `planGoal` in `fleet_workspace.go`; wire `Rollbacker`, `Preferencer`, and `ShipGoal` onto `socketSource` in `attach.go` / `daemon_screen.go`.

Constraints:
- Do NOT touch Batch 1, 2, 4, or Backlog items. Respect the shared-file boundaries in AGENT_INSTRUCTIONS.md.
- Follow the Strict Atomic Commit Protocol and run `gofmt -w . && go vet ./... && CGO_ENABLED=0 go test -race ./...` before every commit.
- Check off Batch 3 in `docs/v1-hardening/CHECKLIST.md`, run the 3-target cross-compile check, push the branch, open a PR targeting `main`, and report back using the Standard Agent Handoff Format.
```

### Agent 4 Prompt — Batch 4: Code Reduction & Cuts
```text
You are assigned Batch 4 (Code Reduction & Cuts) of the Atrui v1.0 Hardening plan.

Read these two files first:
- docs/v1-hardening/AGENT_INSTRUCTIONS.md
- docs/v1-hardening/CHECKLIST.md (section "Batch 4: Code Reduction & Cuts", items 4A through 4C)

Branch: create `chore/v1-batch4-reduction` from `origin/main` in an isolated worktree.
Note: Batch 4 deletes code in files also touched by Batches 1–3 (`fleet.go`, `impl_server.go`, `impl_dispatch.go`, `orchestrator_pass7.go`). Merge Batch 4 LAST after rebasing onto `origin/main` once Batches 1–3 are merged.

Scope & priorities (execute strictly in order 4A -> 4B -> 4C):
- 4A: Delete dead `Groundbox` config/plumbing; delete untested `AgentOpenCode` (`impl_opencode.go` + tests + dispatch case); delete Remy.plus-specific `/api/v1/remy/*` routes (`impl_remy.go`, `impl_digest.go`, tests, mux wiring, interface types); delete `PORTFOLIO.md` generator (`portfolio.go` + `fleet.go` call); delete redundant `fly.toml`, `heroku.yml`, `Procfile`.
- 4B: Trim `internal/tui` FIGlet/ASCII art (10 `.flf` fonts + 5 renderers) down to 1 crisp static wordmark + mark, removing `/font` and `/look` commands and `ui_prefs.go` if unused; add `scripts/sync-assets.sh` (or `go:generate`) so shared fonts/icons/relay home page have one canonical source.
- 4C: Split `CLAUDE.md` (move Passes 1–14 history into `docs/HISTORY.md`, leaving a lean <15 KB `CLAUDE.md` that never truncates); update `README.md` line 175 to match the redesigned single-column Web Overview + drawer; clean up stale terminal screenshots in `docs/images/`.

Constraints:
- Do NOT add new features or touch Backlog items. Keep `site/` and `internal/relay/` drift tests green.
- Follow the Strict Atomic Commit Protocol and run `gofmt -w . && go vet ./... && CGO_ENABLED=0 go test -race ./...` before every commit.
- Check off Batch 4 in `docs/v1-hardening/CHECKLIST.md`, run the 3-target cross-compile check, push the branch, open a PR targeting `main`, and report back using the Standard Agent Handoff Format.
```
