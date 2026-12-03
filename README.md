# Atrui

**An unlimited autonomous AI engineering factory.**

Atrui is a single, fast, open-source program that pools many AI subscription
seats (for example twenty ChatGPT Business logins) and uses them to run coding
agents around the clock. When one seat hits its rate limit, Atrui rests it and
carries on with another one in under a second, so work does not stop.

You write the tickets. Atrui hands each ticket to an agent in its own isolated
copy of your project, checks the result with your test command, and merges only
the work that passes.

> **Status: v0.1, early.** Everything below is built and covered by automated
> tests that use stand-in agents and chat servers. It has not yet been run
> against a live Codex or Claude account, or a live Discord/Telegram chat, so
> expect rough edges. See [Status and limits](#status-and-limits).

- **Pure Go, one binary.** No CGO, no runtime to install, no database server.
  Builds for Linux, macOS and Windows.
- **Never touches `main` with broken work.** A ticket is merged only after its
  own acceptance command passes.
- **Asks a human when stuck.** After three failed attempts a ticket is blocked
  and you get a Discord or Telegram message. Reply `retry` to try again.
- **Live dashboard** on `http://localhost:3000`: seats, cooldown timers,
  tickets, active worktrees and recent commits.

## How it works

```text
   swarm/TASKS.jsonl                    swarm/seats.yaml
   (your tickets)                       (your seats)
         |                                    |
         v                                    v
  +--------------+   next ticket    +------------------+
  |  blackboard  | ---------------> |       pool       |
  |  ticket queue|                  | seats: READY /   |
  |  + test gate |                  | BUSY / COOLDOWN  |
  |  + git merge |                  | 5-hour usage     |
  +--------------+                  +------------------+
         ^                                    | seat
         |                                    v
         |                          +------------------+
         |  merge or retry          |     sandbox      |
         |                          | one git worktree |
         |                          | per ticket       |
         |                          +------------------+
         |                                    | folder
         |                                    v
         |                          +------------------+
         +------------------------- |     harness      |
                  result            | runs Codex or    |
                                    | Claude headless  |
                                    +------------------+
                                       |            |
                          429 rate limit            | 3 failures
                       (seat rests, swap)           | or milestone
                                       v            v
                                +--------+     +----------+
                                |  pool  |     |  notify  |
                                +--------+     | Discord /|
                                               | Telegram |
                                               +----------+

   web: read-only dashboard on :3000, refreshed every 2 seconds
```

Each box is a Go package under `internal/` that exposes one small
`interface.go` and keeps everything else private. The only place that connects
them is `cmd/atrui`.

A ticket's life:

1. **Claim.** `blackboard` picks the next ticket whose dependencies are done and
   whose files are not in use. `pool` hands out a seat of the right role.
2. **Work.** `sandbox` creates a git worktree on branch `atrui/<ticket>`.
   `harness` runs the agent there, using that seat's private login.
3. **Merge.** The work is committed, rebased onto `main`, checked with the
   ticket's `acceptance_cmd`, and fast-forwarded into `main`. If anything fails,
   `main` is left exactly as it was.
4. **Failover.** If the provider answers with a rate limit (HTTP 429), the seat
   rests until it can be used again, a replacement seat takes over the same
   ticket, and the ticket does not lose an attempt.

## Quickstart

You need [Go 1.26+](https://go.dev/dl/), `git`, and the CLI of each provider you
use: [Codex](https://github.com/openai/codex) (`codex`) and/or Claude Code
(`claude`). Your project must be a git repository on branch `main` with at least
one commit.

```bash
git clone https://github.com/koryei/Atrui.git
cd Atrui && CGO_ENABLED=0 go build -o bin/atrui ./cmd/atrui
# put bin/atrui on your PATH, then, inside your own project:
```

**1. Set up the project**

```bash
atrui init
```

Creates `swarm/seats.yaml` (your seats), `swarm/TASKS.jsonl` (your tickets) and
adds `.atrui/` to `.gitignore`. Edit both files for your own project; the
tickets that come with `init` are only examples.

**2. Sign each seat in, once**

```bash
atrui seats login dev-01
atrui seats login dev-02      # ...and so on for every seat in seats.yaml
```

This creates the seat's private login folder and runs the provider's own
sign-in (`codex login` or `claude auth login`) inside it. Atrui never sees your
password or token.

**3. Start the factory**

```bash
atrui start
```

Open <http://localhost:3000> to watch. Press Ctrl-C to stop: running tickets go
back on the queue and their worktrees are removed.

Handy options: `--workers 4` (tickets at the same time), `--once` (stop when
nothing is left to do), `--codex-model`, `--codex-reasoning`, `--claude-model`.
`atrui seats` lists every seat and its state; `atrui status` prints a summary.

## seats.yaml

A seat is one AI subscription login. Roles decide which tickets a seat may take;
`reserve` seats are spares that are used automatically when a role runs out.

```yaml
seats:
  - { id: orch-01,    role: orchestrator, provider: claude, home: "~/.atrui/seats/orch-01" }
  - { id: dev-01,     role: dev,          provider: codex,  home: "~/.atrui/seats/dev-01" }
  - { id: dev-02,     role: dev,          provider: codex,  home: "~/.atrui/seats/dev-02" }
  - { id: design-01,  role: design,       provider: codex,  home: "~/.atrui/seats/design-01" }
  - { id: qa-01,      role: qa,           provider: codex,  home: "~/.atrui/seats/qa-01" }
  - { id: reserve-01, role: reserve,      provider: codex,  home: "~/.atrui/seats/reserve-01" }
```

| Field      | Meaning                                                                 |
| ---------- | ----------------------------------------------------------------------- |
| `id`       | Unique name, used in `atrui seats login <id>` and on the dashboard.     |
| `role`     | `orchestrator`, `dev`, `design`, `qa` or `reserve`.                     |
| `provider` | `codex` or `claude`: which agent program runs on this seat.             |
| `home`     | The seat's private login folder. Holds the login token, never committed. |

The roster file holds **no credentials**. Logins live in each seat's `home`
folder, outside your project.

## Tickets

`swarm/TASKS.jsonl` has one ticket per line:

```json
{"id":"T-1","title":"Add retry to uploads","description":"Retry a failed upload twice.","role":"dev","status":"todo","file_scope":["internal/upload/"],"acceptance_cmd":"go test ./internal/upload/","depends_on":[]}
```

- `file_scope`: the only files or folders the agent may change. Changes outside
  it fail the ticket. Tickets with overlapping scopes never run at the same time.
- `acceptance_cmd`: a shell command that must exit 0 before the work is merged.
- `depends_on`: ticket IDs that must be `done` first.

## Alerts (optional)

Without any setup, alerts are printed to the terminal. To get them in chat, set
environment variables before `atrui start` (keep them out of git; a `.env` file
is already ignored):

| Variable                | Value                                                      |
| ----------------------- | ---------------------------------------------------------- |
| `ATRUI_NOTIFY_PROVIDER` | `console` (default), `discord` or `telegram`               |
| `ATRUI_WEBHOOK_URL`     | Discord webhook address                                    |
| `ATRUI_BOT_TOKEN`       | Telegram bot token (Discord: only needed to read replies)  |
| `ATRUI_CHAT_ID`         | Telegram chat to message                                   |

You are alerted when a ticket fails three times in a row and when every ticket
is done. Reply to an alert with a message containing `retry` to put a blocked
ticket back on the queue.

## Build for every platform

Atrui is pure Go, so it cross-compiles with `CGO_ENABLED=0` and no C toolchain:

```bash
CGO_ENABLED=0 GOOS=linux   GOARCH=amd64 go build -o bin/atrui-linux-amd64       ./cmd/atrui
CGO_ENABLED=0 GOOS=darwin  GOARCH=arm64 go build -o bin/atrui-darwin-arm64      ./cmd/atrui
CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -o bin/atrui-windows-amd64.exe ./cmd/atrui
```

On Windows PowerShell, set the variables first:
`$env:CGO_ENABLED="0"; $env:GOOS="linux"; $env:GOARCH="amd64"; go build -o bin/atrui-linux-amd64 ./cmd/atrui`.

## Development

```bash
CGO_ENABLED=0 go test ./...     # every package, pure Go
go vet ./... && gofmt -l .      # should print nothing
```

| Package              | Job                                                              |
| -------------------- | ---------------------------------------------------------------- |
| `internal/pool`      | Seat registry in SQLite, 5-hour usage window, cooldowns, hot-swap |
| `internal/sandbox`   | One git worktree per ticket, file-scope locks                     |
| `internal/harness`   | Runs Codex and Claude headless, detects rate limits               |
| `internal/blackboard`| Ticket queue, acceptance gate, fast-forward merge, revert         |
| `internal/notify`    | Discord and Telegram alerts with two-way replies                  |
| `internal/web`       | The read-only dashboard                                           |
| `cmd/atrui`          | The command line and the loop that connects everything            |

Contributions are welcome: keep each change small, commit with
[Conventional Commits](https://www.conventionalcommits.org/), and keep packages
talking to each other only through their `interface.go`.

## Security

- Seat logins live in per-seat folders and run-time state in `.atrui/`. Both are
  git-ignored, as are `*.db` files, `worktrees/`, `profiles/` and `.env`.
- Webhook URLs and bot tokens are read from the environment and scrubbed from
  error messages.
- The dashboard is read-only and has no login. It listens on all interfaces by
  default; use `atrui start --addr 127.0.0.1:3000` on a shared network.

## Status and limits

- Not yet exercised against live Codex/Claude accounts or live chat services.
  The Claude flags and the Codex reasoning setting still need confirming.
- A seat without a login folder fails tickets like any other error; run
  `atrui seats login <id>` first.
- While running, `swarm/TASKS.jsonl` is updated in place, so git shows it as
  modified.

## License

[MIT](LICENSE)
