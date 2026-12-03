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
> tests that use stand-in agents, stand-in AI services and stand-in chat
> servers. It has not yet been run against a live Codex, Claude or API account,
> or a live Discord/Telegram chat, so expect rough edges. See
> [Status and limits](#status-and-limits).

- **Pure Go, one binary.** No CGO, no runtime to install, no database server.
  Builds for Linux, macOS and Windows.
- **Never touches `main` with broken work.** A ticket is merged only after its
  own acceptance command passes.
- **Asks a human when stuck.** After three failed attempts a ticket is blocked
  and you get a Discord or Telegram message. Reply `retry` to try again.
- **Two ways to power the agents.** Subscription seats (Codex / Claude logins),
  or pay-per-use API accounts with hard daily and total spending limits.
- **Cannot run away with your money.** Every request is paid through a ledger
  that refuses to pass a daily or total limit, and a single run is stopped after
  15 turns or $1.00.
- **Live dashboard** on `http://localhost:3000`: seats, accounts, money left
  today, cooldown timers, tickets, active worktrees and recent commits.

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

Creates `swarm/seats.yaml` (a template listing 20 seats **and** 10 API
accounts: keep the half you use and delete the other), `swarm/TASKS.jsonl` (three
example tickets) and adds `.atrui/` to `.gitignore`. Edit both files for your own
project; the example tickets are only examples.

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

Handy options: `--workers 4` (tickets at the same time; by default one per
API-account slot up to 24, or 2 with seats), `--max-concurrent-tests 4` (how
many `go test`-style commands may run together), `--once` (stop when nothing is
left to do), `--codex-model`, `--codex-reasoning`, `--claude-model`.
`atrui seats` lists every seat and its state; `atrui status` prints a summary.

Using paid API accounts instead of seats? Skip step 2 and read
[API accounts and budgets](#api-accounts-and-budgets).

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

## API accounts and budgets

Besides seats, Atrui can run tickets on **pay-per-use API accounts** that speak
the common "OpenAI-compatible" chat format. The shipped `swarm/seats.yaml` lists
ten: `agentrun_1` to `agentrun_10`, sharing one address and one 90-day grant.
**When an `accounts:` section is present, every ticket runs through the accounts
and the seats are not used.** Delete the section to use seats only.

**Set it up**

```bash
cp .env.example .env && chmod 600 .env   # then fill in the address and the ten keys
atrui start                                # reads .env by itself
```

`.env` is ignored by git and is the only place keys live. `atrui start` checks
every address and key first and lists everything that is missing.

**Which account gets a ticket**

| Ticket                                      | Tier             | Model                                       |
| ------------------------------------------- | ---------------- | ------------------------------------------- |
| Routine `dev`, `design` and `qa` tickets    | `tier1_particle` | `particle-1` (cheap), the ten accounts take turns |
| `orchestrator` tickets, and any ticket that already failed once | `tier2_openai` | `gpt-6.2-sol` (accounts 1-5) or `gpt-6.2-astra` (accounts 6-10) |

A ticket that needs the stronger tier never drops to the cheap one; if those
accounts are all busy or resting it waits, and cheaper tickets behind it carry
on.

**What happens when an account stops.** On a rate limit (HTTP 429) or when its
daily budget for that tier is reached, the account is parked (resting, or paused
until the next day, UTC) and the same ticket carries on with the next healthy
account of the same tier within about a second.

**Spending limits.** Before each request Atrui sets aside its worst-case cost
and refuses the request if that would pass a limit, so a limit can never be
overshot. Limits, all in `swarm/seats.yaml`:

| Limit                          | Shipped value                                                   |
| ------------------------------ | --------------------------------------------------------------- |
| Each account, `tier1_particle` | $1.00 a day (ten accounts: $10 a day)                           |
| Each account, `tier2_openai`   | $5.00 a day (ten accounts: $50 a day)                           |
| Each account, all tiers        | $6.00 a day, $600 in all                                        |
| All accounts together          | **$60.00 a day** (`global_daily_budget_usd`), $6,000 in all     |
| Sleep line                     | at 95% of the day ($57.00) every account sleeps until midnight UTC |
| One run (safety breaker)       | at most 15 turns and $1.00, then it is stopped and you are alerted |

A day is a UTC day. The sleep line is checked before every request, so after
$57.00 nothing new starts until midnight, and even requests already in flight
cannot take the day past $60.00. (60 x 90 days is $5,400, so the daily caps
leave about $600 of the $6,000 grant unspent; raise the caps if you want all of
it.)

**Workers and tests.** Each account takes at most 3 tickets at once (10 x 3 = 30
slots). Atrui starts up to **24 workers**, a burst across the ten accounts.
Running `go test -race` many times at once can use all of a machine's memory, so
test commands (the agent's own checks and the merge gate) wait in a queue of
**4 at a time** (`--max-concurrent-tests`). Workers spend most of their time
waiting for the AI service, so 24 workers with 4 test places is comfortable on a
16 GB machine. Agents run through Codex or Claude seats run their own tests and
are not covered by this limit.

The agent starts with the ticket, its file scope and a short summary of
`SPEC.md`, and can read other project files one piece at a time when it needs
them. It can only change files inside the ticket's scope, and every request
stays under 8,000 tokens (older tool output is trimmed to make room). The length
of each answer is sent as `max_completion_tokens`; a server that only knows
`max_tokens` is detected on the first request and handled automatically.

> **Replace the placeholder prices.** The prices in `swarm/seats.yaml` are
> deliberately high guesses. Put in your provider's real price list. Atrui
> only knows what you tell it, and the limits are enforced on those prices.

The dashboard shows each account's money left today, its average spend per day,
how many days the total budget lasts at that pace, and which tier each running
ticket is using.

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
| `internal/pool`      | Seats and API accounts in SQLite, waterfall routing, spend ledger and limits |
| `internal/sandbox`   | One git worktree per ticket, file-scope locks                     |
| `internal/harness`   | Runs Codex, Claude, OpenCode or an API account; detects rate limits and enforces run limits |
| `internal/blackboard`| Ticket queue, acceptance gate, fast-forward merge, revert         |
| `internal/notify`    | Discord and Telegram alerts with two-way replies                  |
| `internal/web`       | The read-only dashboard                                           |
| `cmd/atrui`          | The command line and the loop that connects everything            |

The tickets in this repository's own `swarm/TASKS.jsonl` are Atrui's v1.0 plan
(`init` does not copy them; it copies `swarm/TASKS.example.jsonl`). To let Atrui
work through its own list, clone the repository, copy `.env.example` to `.env`
and run `atrui start`.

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

- Not yet exercised against live Codex/Claude accounts, live API accounts or
  live chat services. The Claude flags and the Codex reasoning setting still
  need confirming.
- Prices and model names in `swarm/seats.yaml` are placeholders. Check them
  against your provider before a long run.
- A run stopped by the safety breaker counts as a failed attempt, so its retry
  moves to the stronger (more expensive) tier. The 15-turn and $1.00 limits are
  per attempt, shared across account switches, not per ticket across attempts.
- The OpenCode runner has not been run against a real OpenCode install and does
  not keep separate logins per seat.
- A seat without a login folder fails tickets like any other error; run
  `atrui seats login <id>` first.
- While running, `swarm/TASKS.jsonl` is updated in place, so git shows it as
  modified.

## License

[MIT](LICENSE)
