# Atrui v1.0 Pre-Release Hardening Checklist

Strictly ordered, file-by-file fix checklist grouped into 4 independent batches.

**Hard Gate:** Do not start anything in the v1.0 Feature Backlog until Batches 1–4 are merged into `main` and pass both automated checks (`gofmt -w . && go vet ./... && CGO_ENABLED=0 go test -race ./...` + cross-compile) and the Live Verification Gate below.

---

## Batch 1: Critical Security
**Branch:** `fix/v1-batch1-security`  
**Goal:** Close shell injection, `.env` secret leakage, privilege escalation, symlink escape, broken login throttling, and unsafe update/notification paths.

### 1A. Shell Injection & Scope Sanitization
- [x] `internal/blackboard/impl_store.go` — Add strict `FileScope` allowlist validation (relative path segments matching `^[A-Za-z0-9._/@+-]+$`, reject `..`, leading `-`, and control/newline chars) inside `validateTickets`.
- [x] `cmd/atrui/ask.go` — Enforce the same strict path allowlist in `splitFiles` (lines 225-233) so LLM-emitted `NEW_TICKET` scopes cannot carry shell metacharacters.
- [x] `cmd/atrui/quickgate.go` — Validate and POSIX single-quote every path before `{files}` substitution in `quickCheckFor` (lines 63-67); expand `goPackagesOf` (line 89) to reject `\n`, `\r`, `(`, `)`, `\`, and `#`.
- [x] `cmd/atrui/rust.go` — Replace the partial denylist in `plainScopeEntry` (line 183) with the same strict path allowlist.
- [x] `cmd/atrui/quickgate_test.go` & `internal/blackboard/blackboard_test.go` — Add regression tests verifying shell metacharacters, newlines, and subshells in `FileScope` are rejected or safely quoted.

### 1B. Stop Leaking `.env` Secrets to Child Subprocesses
- [x] `cmd/atrui/dotenv.go` — Track keys loaded from `.env` and provide a shared `scrubbedEnv(extra ...string) []string` helper that strips `AGENTRUN_*`, `MISTRAL_*`, `OPENAI_*`, `ANTHROPIC_*`, `RELAY_KEY`, `ATRUI_RELAY_KEY`, `DISCORD_*`, `TELEGRAM_*`, `ATRUI_LOG_WEBHOOK_URL`, and any `.env`-loaded keys.
- [x] `internal/harness/impl_gateway_tools.go` — Replace `os.Environ()` in `runCheck` (line 440) with scrubbed env.
- [x] `internal/harness/impl_runner.go` — Replace `os.Environ()` in CLI runner setup (line 66) with scrubbed env (preserving only seat-specific `CODEX_HOME`/`CLAUDE_CONFIG_DIR` and `nonInteractiveEnv`).
- [x] `internal/blackboard/impl_acceptance.go` — Replace `os.Environ()` in `runAcceptance` and `Setup` (line 37) with scrubbed env.
- [x] `internal/sandbox/impl_local.go` — Set `cmd.Env` to scrubbed env in `RunCmd` (lines 89-91) instead of leaving it `nil` (which inherits `os.Environ()`).
- [x] `cmd/atrui/baseline.go`, `cmd/atrui/stage_verify.go`, `cmd/atrui/orchestrator_goal.go`, `cmd/atrui/orchestrator_pass7.go` — Pass scrubbed env into baseline checks (line 59), stage verify (line 189), `PreviewCmd` (line 101), and `execRunner` (line 102).
- [x] `cmd/atrui/dotenv_test.go` & `internal/harness/gateway_tools_test.go` — Add tests confirming `AGENTRUN_KEY_*`, `RELAY_KEY`, and webhook URLs are absent inside test/check subprocesses.

### 1C. Privilege Escalation & Path/Symlink Containment
- [x] `cmd/atrui/references.go` — Check `looksSecret` on **both** `clean` and the symlink-resolved `full` path (lines 148-154); block any path containing `.atrui` or `.git` segments case-insensitively (lines 223-235); block CGNAT `100.64.0.0/10` and non-public IPv4/IPv6 ranges via `net/netip` in `isPublic` (lines 100-103).
- [x] `cmd/atrui/references_test.go` — Add tests blocking `@.atrui/passcode`, `@.atrui/session.key`, `@.git/config`, in-repo symlinks to `.env`, and `100.64.0.1`.
- [x] `internal/harness/impl_gateway_tools.go` — Fix dangling symlink write escape in `insideRoot` (lines 195-215, 398) using `os.OpenRoot(t.root)` (or `os.Lstat` per path segment); make `resolve()` and `protectedPath()` case-insensitive; block `.atrui` in `resolve()`/`listFiles()`; apply `secretName` + `redact()` to `readFile()`.
- [x] `internal/harness/impl_agentrun_sync.go` — Guard `fetchOne` (lines 390-412) with `os.Lstat` / `os.OpenRoot` so write-back cannot follow a dangling symlink outside the worktree.
- [x] `internal/blackboard/impl_commit.go`, `internal/blackboard/impl_gitexec.go`, `internal/sandbox/impl_git.go` — Reject changes to `.git`, `.atrui`, `.env*`, `.gitmodules`, and out-of-tree symlinks (`120000`) regardless of `FileScope`; pass `-c core.hooksPath=/dev/null` on automated git commands.
- [x] `internal/harness/gateway_tools_test.go` & `internal/harness/agentrun_sync_test.go` — Add tests for dangling symlink escape, `.ENV` case bypass, and `.atrui/passcode` read refusal.

### 1D. IPC Socket Isolation & Permissions
- [x] `internal/bus/impl_socket.go` — Ensure socket parent dir is `0o700` (explicit `os.Chmod`), verify peer UID (`SO_PEERCRED`/`LOCAL_PEERCRED` where supported), bound concurrent socket handlers (e.g., semaphore of 64), enforce handler timeout, and cap `Call()` response reads with `io.LimitReader`.
- [x] `cmd/atrui/daemon.go`, `cmd/atrui/daemon_screen.go`, `cmd/atrui/attach.go` — Split agent IPC (`agent.sock`: `contract|lock|emit|ping|done` only) from owner control IPC (`control.sock`: `screen.*`) so local agents/tests cannot invoke `screen.submit`.
- [x] `internal/update/impl_cache.go`, `cmd/atrui/runlog.go`, `cmd/atrui/relay_config.go`, `internal/lessons/impl_store.go`, `internal/pool/impl_sqlite.go`, `internal/bus/impl_bus.go` — Standardize all `.atrui` / `~/.atrui` directory creation to `0o700` (with `Chmod`), and `Chmod(0o600)` SQLite DB files after opening.
- [x] `internal/bus/socket_test.go` & `cmd/atrui/attach_test.go` — Add tests verifying agent socket refuses `screen.submit` and respects socket/dir permissions.

### 1E. Web Auth, Throttling, Clickjacking, SSRF & Notifications
- [x] `internal/web/impl_server.go` — Bind `listenNearDefault()` (line 80) to `127.0.0.1:<port>` instead of `:<port>`; add security headers (`X-Frame-Options: DENY`, `Content-Security-Policy: frame-ancestors 'none'`, `X-Content-Type-Options: nosniff`); require `sameOriginJSON` on `POST /api/logout`.
- [x] `internal/web/impl_login.go` — Fix broken exponential backoff (lines 453-459: stop resetting `rec.failures = 0` when lock expires; reset only on `Clear()` or after `attemptsForget`); prevent relay single-IP lockout DoS (pass verified relay visitor key or rate-limit per visitor IP at relay edge); set `Secure` on cookies when forwarded over HTTPS.
- [x] `internal/web/impl_control.go` & `internal/web/impl_safety.go` — Restrict `SetBudget` (add sanity upper cap too), `ShipGoal`, `RollbackGoal`, and `Recover` to `roleOwner`.
- [x] `internal/relay/impl_client.go`, `internal/relay/impl_pairing_http.go`, `relay-worker/src/index.js` — Add `Secure` attribute on `Set-Cookie` when relay URL is `https://`; add HSTS header on `relay-worker`; stop blindly trusting `X-Forwarded-For` in `visitorOf()` (`impl_pairing_http.go:109`) unless explicitly configured behind a trusted proxy.
- [x] `internal/harness/impl_agentrun_client.go` & `internal/harness/impl_gateway.go` — Add connect-time public-IP `Dialer.Control` check on cross-origin `Upload.URL` and restrict `Upload.Method` to `PUT`/`POST` (lines 559-605); disable HTTP redirects on `gatewayAdapter.client` (`impl_gateway.go:25`).
- [x] `internal/harness/impl_redact.go` & `cmd/atrui/orchestrator_humans.go` — Expand `secretValue` regex (`github_pat_`, `AIza`, webhook URLs, `://user:pass@`, JWTs, `whsec_`/`rk_live_`); scrub `lastError` before `o.notifier.AlertHuman` (lines 54-64).
- [x] `internal/notify/interface.go`, `internal/notify/impl_discord.go`, `internal/notify/impl_telegram.go` — Add `AllowedUserIDs` allowlist and verify `Author.ID` / `From.ID` before accepting any two-way reply.
- [x] `internal/update/impl_install.go` & `site/install.sh` — Enforce HTTPS-only redirects restricted to GitHub release hosts, cap binary download size via `io.LimitReader`, harden `curl --proto '=https' --tlsv1.2` / `wget --https-only`, and include `$build` in `install.sh` cleanup trap.
- [x] `cmd/atrui/projectcheck.go`, `cmd/atrui/project_clone.go`, `cmd/atrui/cmd_uninstall.go`, `cmd/atrui/paths.go`, `internal/connect/impl_envfile.go`, `internal/harness/impl_codex.go`, `cmd/atrui/goal_qa.go` — Require opt-in/hash approval (or move to `projects.yaml`) for repo `.atrui/test-cmd` & `.atrui/quick-cmd`; harden `git clone` (`--`, `-c protocol.file.allow=never -c core.hooksPath=/dev/null`, reject `.`/`..` `repoName`); re-check `checkPurgeable` after confirmation and check nested `.git` dirs; reject `\r`/`\n` in `setEnv`; add `--` before `req.Prompt` in `codex` and `-e` in `goal_qa.go:283`.
- [x] `internal/web/web_login_test.go`, `internal/web/web_access_test.go`, `internal/notify/notify_webhook_test.go`, `internal/update/update_test.go` — Add unit tests covering exponential backoff doubling (1m -> 2m -> 4m), localhost default bind, clickjacking headers, unauthorized Discord/Telegram sender rejection, and HTTPS-only updater redirects.

---

## Batch 2: Concurrency & Shutdown Bugs
**Branch:** `fix/v1-batch2-concurrency`  
**Goal:** Eliminate build-tree corruption, shutdown races, goroutine leaks, SQLite lock failures, and stranded budget holds.

### 2A. Fix `.atrui/verify` Working Tree Race
- [x] `cmd/atrui/orchestrator.go` — Add `verifyDirMu sync.Mutex` field on `orchestrator`.
- [x] `cmd/atrui/stage_verify.go` — Acquire `o.verifyDirMu` around the entire `verifyCheckout` -> `setup` -> `build` -> `test` sequence in `fullSuiteAt` (lines 139-183).
- [x] `cmd/atrui/goal_qa.go` — Acquire the same `o.verifyDirMu` around `verifyCheckout` -> `setup` -> `build` -> `test` in `runQAChecks` (lines 84-126).
- [x] `cmd/atrui/stage_verify_test.go` — Add a `-race` test invoking `fullSuiteAt` and `runQAChecks` concurrently against the same repo to verify zero working-tree collisions or `.git/index.lock` errors.

### 2B. Fix Shutdown Ordering & Untracked Goroutines
- [x] `cmd/atrui/orchestrator.go` — Move `o.background.Wait()` to execute **before** `o.env.DestroyAll(cleanup)` (currently `defer o.background.Wait()` at line 236 runs after line 271).
- [x] `cmd/atrui/goal_loop.go` — Track `makePreview(rec)` (line 173) under `o.background` and pass a cancellable context instead of launching an unmanaged goroutine.
- [x] `cmd/atrui/fleet_serve.go` — Bind `timelineRecorder.start` (line 76) and `f.ipc.Run` (line 102) to `runCtx` and join them on exit before `defer tl.Close()` / `defer events.Close()`; track and join `charges.run(runCtx)` (line 123) **before** calling `charges.settleAll(finalCtx)` (line 142) and closing `events`.
- [x] `cmd/atrui/fleet.go` — Track `srv.Serve(ctx)` (line 182) and cleanly wait on background loops on context cancel.
- [x] `cmd/atrui/orchestrator_test.go` & `cmd/atrui/charges_test.go` — Add shutdown `-race` tests verifying no writes hit closed DBs/event buses and no background git ops run during `DestroyAll`.

### 2C. Fix SQLite Contention & Stranded Ledger Reservations
- [x] `internal/bus/impl_bus.go` — Call `db.SetMaxOpenConns(1)` for on-disk `bus.db` (lines 54-62), not only `:memory:`.
- [x] `internal/kpi/impl_timeline.go` — Call `db.SetMaxOpenConns(1)` for on-disk `timeline.db` (lines 29-37), not only `:memory:`.
- [x] `internal/pool/impl_ledger.go` — Switch write transactions in `inTx` (lines 224, 527) to `BEGIN IMMEDIATE`; move `r.finish()` **after** successful `r.l.db.Exec(...)` in `Settle`, `SettleUSD`, and `Park` (lines 419-474) so a DB error does not permanently strand a hold; wrap `spendByAccount()` + `addTierSpending()` (lines 339-393) in one read transaction.
- [x] `internal/pool/pool_ledger_test.go` & `internal/bus/bus_test.go` — Add concurrent multi-handle `-race` tests and failed-DB-write retry tests for `SettleUSD`/`Park`.

### 2D. Harden JSONL Stores & Bound In-Memory Maps
- [x] `cmd/atrui/goals.go` — Canonicalize paths with `filepath.Abs` in `goalLogs` (line 117), take `g.updateMu` in `append()`, compact `goals.jsonl` atomically on `update()`, and call `tmp.Sync()` before `os.Rename`.
- [x] `internal/blackboard/impl_store.go` & `internal/lessons/impl_store.go` — Add `tmp.Sync()` before `os.Rename` on atomic writes.
- [x] `cmd/atrui/charges.go`, `cmd/atrui/goal_loop.go`, `internal/kpi/impl_timeline.go`, `cmd/atrui/swarm.go` — Evict settled entries from `chargeReconciler.warned`, finished goals from `goalLoopState.retryAt` and `timeline.sizes`, and fix `swarm.dropOldestEnded()` (lines 157-175) to fall back to evicting the oldest stale agent if `EventAgentFinished` was dropped.

---

## Batch 3: Broken Day-1 Paths
**Branch:** `fix/v1-batch3-day1-paths`  
**Goal:** Make every advertised provider, diagnostic command, local model, git workflow, and attached terminal actually work in real life.

### 3A. Fix Direct Anthropic API Keys
- [x] `internal/pool/interface.go` & `internal/pool/impl_accounts.go` — Add `ProviderAnthropic = "anthropic"` alongside `ProviderOpenAICompatible` and `ProviderAgentRun`.
- [x] `internal/harness/impl_anthropic.go` *(new)* — Implement a minimal native Anthropic Messages API adapter (`POST /v1/messages`, `x-api-key`, `anthropic-version: 2023-06-01`, tool calling + `Ask` support, no redirects, error key scrubbing).
- [x] `internal/harness/impl_dispatch.go`, `cmd/atrui/accounts.go`, `cmd/atrui/orchestrator_accounts.go` — Route `ProviderAnthropic` accounts to the native Anthropic adapter instead of OpenAI `/v1/chat/completions`.
- [x] `internal/connect/impl_catalog.go`, `internal/connect/impl_adopt.go`, `internal/connect/impl_save.go` — Replace fake default model `claude-sonnet-5-5` with a real current Anthropic model ID and save Anthropic keys with `ProviderType: pool.ProviderAnthropic`.
- [x] `internal/harness/anthropic_test.go` & `internal/connect/connect_save_test.go` — Add fake-server tests covering tool loops, `Ask`, 429 handling, and `atrui connect` round-trip.

### 3B. Fix Local Ollama / Keyless Gateways
- [x] `internal/connect/impl_validate.go` — Allow an empty API key when `cleanAddress` targets loopback (`localhost`, `127.0.0.1`, `::1`), while still requiring keys for remote `https://` hosts.
- [x] `cmd/atrui/accounts.go` — Update `checkAccountsReady` and `hasPlaceholderKey` (lines 64-67, 95-98) so loopback `openai_compatible` accounts with no `api_key_env` are not skipped at startup.
- [x] `internal/harness/impl_gateway_http.go` — Omit `Authorization: Bearer` header when key is empty (for local keyless Ollama/vLLM).
- [x] `internal/connect/connect_validate_test.go` & `cmd/atrui/accounts_test.go` — Add tests for keyless `http://127.0.0.1:11434/v1` Ollama connect + startup.

### 3C. Fix `atrui doctor` & `atrui status` for All Providers
- [x] `cmd/atrui/cmd_doctor.go` — Remove hardcoded `Model: "particle"` (line 100) so `doctor` tests each configured account using its own configured tier/model; expand `connectKind` (lines 168-173) to validate OpenAI, Anthropic, Mistral, and Gateway keys in Step 1.
- [x] `cmd/atrui/cmd_status.go` — Display connected API accounts (state, daily paid/held, cooldowns) and open goals alongside seats instead of printing `Seats: 0 total` in account mode.
- [x] `cmd/atrui/cmd_doctor_test.go` & `cmd/atrui/main_test.go` — Add tests for `atrui doctor` and `atrui status` against OpenAI, Anthropic, Ollama, and AgentRun rosters.

### 3D. Fix AgentRun Casual Chat Hold & Latency
- [x] `cmd/atrui/chat_asker.go` & `internal/chat/impl_router.go` — Prevent casual prompt-bar questions from triggering a `$1.00` hold and 30s agent run on hosted AgentRun: prefer an `openai_compatible`/`anthropic` account for `internal/chat` when available, and if only AgentRun is connected route simple status/steering questions through deterministic `rulesReply` first instead of starting a paid AgentRun agent session.
- [x] `cmd/atrui/chat_e2e_test.go` — Add test verifying casual status questions on an AgentRun-only setup do not park a `$1.00` hold.

### 3E. Fix Git Default Branch, Baseline Billing & Attached TUI Parity
- [x] `cmd/atrui/orchestrator_stage.go` & `cmd/atrui/goal_loop.go` — Auto-detect the repository's default branch (`git symbolic-ref refs/remotes/origin/HEAD`, fallback `main` -> `master`) instead of hardcoding `"main"`; replace the Go-only PR body (`"passed gofmt, go vet..."`, line 100) with the project's actual acceptance command.
- [x] `cmd/atrui/fleet_workspace.go` — Wait for `checkBaseline` to pass (or hit `baselineMemo`) **before** paying the LLM in `planGoal` (lines 160-175), so a failing baseline costs $0.
- [x] `cmd/atrui/attach.go` & `cmd/atrui/daemon_screen.go` — Wire `Rollbacker`, `Preferencer`, and `ShipGoal` onto `socketSource` so an attached second terminal has full control parity.
- [x] `cmd/atrui/stage_sync_test.go`, `cmd/atrui/baseline_test.go`, `cmd/atrui/attach_test.go` — Add tests for `master`-branch repos, zero-LLM-spend on failing baseline, and `/rollback` over `socketSource`.

---

## Batch 4: Code Reduction & Cuts
**Branch:** `chore/v1-batch4-reduction`  
**Goal:** Delete dead, half-wired, and cosmetic bloat and clean up repo hygiene before adding any new v1.0 features.

### 4A. Remove Dead & Single-App-Specific Code
- [ ] `internal/projects/interface.go`, `cmd/atrui/fleet.go`, `cmd/atrui/orchestrator_pass7.go` — Delete unused `Groundbox` field and plumbing.
- [ ] `internal/harness/impl_opencode.go`, `internal/harness/opencode_test.go`, `internal/harness/interface.go`, `internal/harness/impl_dispatch.go`, `internal/harness/harness_test.go`, `internal/harness/ask_test.go` — Delete untested `AgentOpenCode` stub and references.
- [ ] `internal/web/impl_remy.go`, `internal/web/impl_digest.go`, `internal/web/web_remy_test.go`, `cmd/atrui/remy_dispatch_test.go`, `internal/web/impl_server.go`, `internal/web/interface.go` — Remove Remy.plus-specific `/api/v1/remy/*` routes from core.
- [ ] `cmd/atrui/portfolio.go` & `cmd/atrui/fleet.go` — Delete `PORTFOLIO.md` generator and its untracked goroutine.
- [ ] `fly.toml`, `heroku.yml`, `Procfile` — Delete redundant relay PaaS configs (keep `relay-worker/` for Cloudflare and `Dockerfile` for self-hosting).

### 4B. Trim Cosmetic TUI Bloat & Deduplicate Static Assets
- [ ] `internal/tui/impl_figlet.go`, `internal/tui/impl_figlet_test.go`, `internal/tui/impl_ascii.go`, `internal/tui/impl_ascii_test.go`, `internal/tui/impl_art.go`, `internal/tui/impl_art_test.go`, `internal/tui/fonts/*`, `internal/tui/look_test.go`, `internal/tui/impl_commands.go`, `cmd/atrui/ui_prefs.go` — Trim the 10 FIGlet fonts (~177 KB) and 5 ASCII renderers (~1,021 LOC) down to 1 crisp static wordmark + mark, removing `/font` and `/look` complexity.
- [ ] `scripts/sync-assets.sh` *(new)* + `site/`, `relay-worker/public/`, `internal/relay/static/`, `internal/web/fonts/` — Establish one canonical source for shared fonts/icons/relay home page instead of hand-copying 3–5 duplicates.

### 4C. Repo Hygiene & Docs Cleanup
- [ ] `CLAUDE.md` & `docs/HISTORY.md` *(new)* — Move Passes 1–14 changelog out of `CLAUDE.md` (currently 80 KB and truncating!) into `docs/HISTORY.md`, leaving a lean <15 KB `CLAUDE.md` with only current architecture & rules.
- [ ] `README.md` — Update Web Console description (line 175) to match the redesigned single-column Overview + right-hand drawer.
- [ ] Workspace & git cleanup — Remove stale terminal screenshots in `docs/images/` (or retake them), delete untracked local binaries (`atrui`, `bin/`, `relay-worker/.wrangler/`), and fix `origin/HEAD` (`git remote set-head origin -a`).

---

## Live Verification Gate (Required Before Any Backlog Features)
Run all 5 checks against real services (no mocks) once Batches 1–4 are merged into `main`:
1. `gofmt -w . && go vet ./... && CGO_ENABLED=0 go test -race ./...` + cross-compile (`linux/amd64`, `darwin/arm64`, `windows/amd64`).
2. `atrui doctor` passes on: OpenAI key, direct Anthropic key, local Ollama (no key), and AgentRun key.
3. End-to-end 1-goal run on a real Go repo and a real TypeScript/Rust repo (confirm `.env` keys are invisible inside tests, stage verify + QA do not collide, and shutdown exits cleanly with zero orphan processes).
4. Live AgentRun run confirming async charge settlement (`held` -> `settled`) and confirming casual chat does not trigger `$1.00` holds.
5. Live remote access check via `app.atrui.tech` verifying passcode brute-force backoff doubles past 60s and `collaborator` cannot read `@.atrui/passcode` or run owner-only actions.

---

## Separate Backlog: Must-Have v1.0 Features
**DO NOT START until Batches 1–4 pass the Live Verification Gate.**

1. **Plan preview / approval gate (`--approve` / interactive review)** — Show planned tickets, target files, and estimated cost before queuing wave 1 so you can approve, edit, or drop bad tasks before spending money.
2. **Immediate abort of in-flight workers** — Track active ticket `context.CancelFunc` per goal/ticket so `cancel_goal` / `abort <task>` stops a runaway worker immediately instead of waiting up to 30 minutes.
3. **Per-goal budget cap & live provider pause/model switch** — Add `--goal-cap` (e.g., `$3.00` default, inline `cap:$5`) and runtime `DisableAccount`/`EnableAccount` in `internal/pool` without editing YAML or restarting.
4. **True Hybrid mode (or CLI-seat planning)** — Stop API accounts from completely disabling Claude/Codex CLI seats; allow an API key for planning/chat/auditing while subscription seats do the coding (or allow `claude -p` / `codex exec` to plan).
5. **TUI ↔ Web Console parity polish:**
   - Add explicit **Talk / Build** mode toggle to the TUI (`internal/tui/impl_model.go`).
   - Add `/ship` and two-step confirmation on `/rollback` to the TUI.
   - Stop hijacking `1`/`2`/`3` away from view tabs when a goal needs attention (`internal/tui/impl_model.go:577-588`).
   - Auto-select the sole project in the Web Console (`internal/web/static/views/composer.js`) so `@file` works without manual project selection.
6. **`cmd/atrui` package decomposition** — Extract `internal/orchestrator`, `internal/goals`, `internal/projectcheck`, and `internal/demo` out of the 99-file `package main`.
