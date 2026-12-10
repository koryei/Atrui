# Atrui in depth

> This is the detailed reference: roster files, budgets, stage branches and
> the commands agents use. If you just want to build something, the
> [README](../README.md) is all you need.

**An unlimited autonomous AI engineering factory.**

Atrui is a single, fast, open-source program that pools many AI subscription
seats (for example twenty ChatGPT Business logins) and uses them to run coding
agents around the clock. When one seat hits its rate limit, Atrui rests it and
carries on with another one in under a second, so work does not stop.

You write the tickets. Atrui hands each ticket to an agent in its own isolated
copy of your project, checks the result with your test command, and merges only
the work that passes.

> **Status: v1.0, young.** Everything below is built and covered by automated
> tests that use stand-in agents, stand-in AI services and stand-in chat
> servers. Parts have been tried against a live AgentRun key, but it has not
> been run against a live Codex or Claude login, or a live Discord/Telegram
> chat, so expect rough edges. See [Status and limits](#status-and-limits).
> For the everyday guide, with pictures, read the [README](../README.md).

- **Pure Go, one binary.** No CGO, no runtime to install, no database server.
  Builds for Linux, macOS and Windows.
- **Never touches `main` with broken work.** A ticket is merged only after its
  own acceptance command passes.
- **Asks a human when stuck.** After three failed attempts a ticket is blocked
  and you get a Discord or Telegram message. Reply `retry` to try again.
- **Two ways to power the agents.** Subscription seats (Codex / Claude logins),
  or pay-per-use API accounts (AgentRun Cloud, or any OpenAI-compatible service)
  with hard daily and total spending limits.
- **Cannot run away with your money.** Every request is paid through a ledger
  that refuses to pass a daily or total limit, and a single run is stopped after
  15 turns or $1.00.
- **Web console** on `http://localhost:28784`: the workspace in the browser
  (goals, live feed, details, prompt bar) with Swarm, Spend and Settings tabs,
  a six-digit passcode, and a 24-hour scorecard. Other computers need an invite
  link (`atrui share`) or the passcode (`atrui passcode`).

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

   web: console on :28784 (invite links or a passcode for other computers), streamed live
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
use: [Codex](https://github.com/openai/codex) (`codex`), Claude Code
(`claude`) and/or Mistral Vibe (`vibe`). Your project must be a git repository on branch `main` with at least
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
sign-in (`codex login`, `claude auth login` or `vibe --setup`) inside it. Atrui
never sees your password or token. Vibe seats run the CLI's headless mode with
`VIBE_HOME` pointing at that folder.

**3. Start the factory**

```bash
atrui start
```

Open <http://localhost:28784> to watch. Press Ctrl-C to stop: running tickets go
back on the queue and their worktrees are removed.

Handy options: `--workers 4` (the most tickets at the same time; by default one
per API-account slot up to 24, or 2 with seats), `--max-concurrent-tests 4` (how
many `go test`-style commands may run together), `--once` (stop when nothing is
left to do), `--codex-model`, `--codex-reasoning`, `--claude-model`.
`atrui seats` lists every seat and its state; `atrui status` prints a summary.

**Agents follow the workload.** Atrui does not start every agent up front. It
starts one; each time that agent takes a ticket and more are still waiting, it
starts one more agent per waiting ticket, up to the `--workers` ceiling. When the
queue goes quiet, extra agents stop after 30 seconds and one stays. The ceiling
is also limited by `max_concurrent` on each account in `swarm/seats.yaml`, the
daily budgets, and `--max-concurrent-tests`, so raise those if you want a wider
wave.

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

Besides seats, Atrui can run tickets on **pay-per-use API accounts**. The shipped
`swarm/seats.yaml` lists ten: `agentrun_1` to `agentrun_10`, sharing one address
and one 90-day grant. **When an `accounts:` section is present, every ticket runs
through the accounts and the seats are not used.** Delete the section to use
seats only.

Each account says how it is reached with `provider_type`:

| `provider_type`     | What it is                                                                                  |
| ------------------- | ------------------------------------------------------------------------------------------- |
| `agentrun`          | **AgentRun Cloud.** AgentRun runs the whole agent for you. See the next section.            |
| `bedrock`           | **Amazon Bedrock.** Atrui's own agent over Bedrock's Converse API, paid request by request.  |
| `openai_compatible` | Any service that speaks the common "OpenAI chat" format. Atrui runs its own small agent against it and pays request by request. |

All kinds share the same routing, failover and spending limits, described after
the AgentRun section.

### Amazon Bedrock

An Amazon Bedrock account reaches the regional runtime endpoint
(`https://bedrock-runtime.<region>.amazonaws.com`) with an AWS credential:

```yaml
  - id: bedrock_1
    provider_type: bedrock
    base_url: "https://bedrock-runtime.${BEDROCK_1_REGION}.amazonaws.com"
    api_key_env: BEDROCK_1_ACCESS_KEY_ID
    secret_key_env: BEDROCK_1_SECRET_ACCESS_KEY
    session_token_env: BEDROCK_1_SESSION_TOKEN   # optional, for temporary credentials
    tier: tier1_particle
    model: amazon.nova-lite-v1:0
    prices: { input_per_mtok: 0.3, output_per_mtok: 1.2 }
    daily_budget_usd: 5
    total_budget_usd: 50
```

`api_key_env` names the AWS access key id, `secret_key_env` its secret, and
`session_token_env` the optional session token. Requests are signed (AWS
Signature Version 4, implemented in plain Go in `internal/aws`). With no
secret key, the value in `api_key_env` is sent as a bearer token instead, which
is how a single Bedrock API key works. The region is read from the endpoint's
host name, or from `AWS_REGION` when the address does not name one.

The agent is the same loop as an OpenAI-compatible account (tools, file scope,
runaway breaker); only the protocol differs. Model ids come from Bedrock's own
model list, and the prices must be filled in for the model you choose, or the
spending numbers will be estimates.

### AgentRun Cloud

[AgentRun](https://github.com/Parcha-ai/agentrun) (Apache-2.0) is a platform that
runs AI agents for you. It is not a chat server: Atrui creates an agent there,
starts a *run* with a spending cap, waits for it, and takes the finished files.
AgentRun does the model calls itself and bills the run to your workspace's
credits.

**Set it up**

1. Sign in to the [AgentRun console](https://console.agentrun.ai/) and open
   **Settings, Billing**. Claim your **Partner credits** there (or add funds).
2. Create API keys in the console, one per account (they start with `ar_live_`).
3. Fill in the file that only you keep:

```bash
cp .env.example .env && chmod 600 .env   # then fill in the address and the ten keys
atrui start                                # reads .env by itself
```

`.env` is ignored by git and is the only place keys live. The address is
`AGENTRUN_BASE_URL=https://api.agentrun.ai/v2`. `atrui start` checks every
address and key first and lists everything that is missing.

**How one ticket runs**

1. Atrui sets the run's spending cap aside from the account's budget (see
   *Spending limits* below). That amount is the cap given to AgentRun.
2. It creates the agent once per account and model (the agent's name comes from
   a fingerprint of its settings, so a restart finds it again).
3. It sends the files the ticket may change, as they are now, plus one
   read-only file, `ATRUI_CONTEXT.md`, holding the project's other small text
   files for reference.
4. It starts the run and checks on it until it ends.
5. It copies back **only the files inside the ticket's `file_scope`**. Anything
   else the agent wrote is ignored. Deleting a file is not copied back.
6. The ticket's own `acceptance_cmd` then runs **on your machine**, as always. It,
   not the agent, decides whether the work is accepted.

> **Privacy.** To do its work, AgentRun receives the text files of your ticket's
> worktree (the files the ticket may change, and the project's other small text
> files). Hidden files, build folders, binary files and files with names like
> `*.pem` or `*.key` are never sent. A file that contains something that looks
> like a key or a token (a made-up key in a test, say) is still sent, but with
> that value replaced by a marker such as `[REDACTED-1]`; a private key is hidden
> from its first line to its last. The real value never leaves this computer.
> When the agent hands the file back, Atrui puts the real values back in place of
> the markers, so your files are never rewritten to say "REDACTED". Do not use
> AgentRun accounts on code you may not share with them.

**What Atrui does when AgentRun says no**

| AgentRun answers                                | What Atrui does                                                               |
| ----------------------------------------------- | ----------------------------------------------------------------------------- |
| `429 rate_limited`                              | At once (nothing waits): the account rests and the ticket continues on the next account of the same tier. |
| `402 insufficient_credits` or `spend_cap_reached` | The account's tier is paused until the next UTC midnight; the ticket moves on. |
| The run stops at its cap (parked, waiting for a person) | The run is cancelled, a human gets an informational alert, and the attempt counts as failed. |
| The agent asks a question                       | No one is there to answer: the run is cancelled and the attempt fails with the question as the reason. |
| Anything else                                   | The attempt fails with AgentRun's own message.                                |

**The AgentRun routes Atrui uses**, taken from AgentRun's published API
description and client libraries (checked on 2026-12-02):

| Purpose                 | Request                                                     |
| ----------------------- | ----------------------------------------------------------- |
| Sign in                 | header `Authorization: Bearer <key>` on every request       |
| Create an agent         | `POST /agents` (an agent that already exists answers `409 agent_exists`, which is fine) |
| Start a run             | `POST /agents/{agent_id}/runs` with `input`, `file_ids`, `max_cost_usd` (answers `202`) |
| Follow a run            | `GET /runs/{run_id}` (status, cost in dollars, token counts, final answer) |
| Stop a run              | `POST /runs/{run_id}/cancel`                                |
| Send a file             | `POST /files`, then send the bytes to the upload address it names |
| Get a run's files       | `GET /runs/{run_id}/files`, then `GET /runs/{run_id}/files/{path}` |

**Not yet confirmed with a live key.** Reading the source cannot settle these,
so the first real run should be a small one:

- AgentRun's frozen hosted API description has **no `model` field** on an agent
  (it says the host chooses the model), while its newer open-source server
  accepts one. Atrui sends the model (`particle/particle-1`, `openai/gpt-6.2-sol`,
  `openai/gpt-6.2-astra`). If your AgentRun refuses it, the ticket fails with a
  message that says so, rather than quietly running on a different model.
- Whether AgentRun's token count `input` includes the cached tokens. This only
  affects the token columns in the ledger; the money booked is always the
  dollar cost AgentRun reports.
- The agent is given only the file tools (`read`, `write`, `edit`). The shell
  tool is left off because it needs a sandbox, so the agent cannot run your
  tests itself; the local `acceptance_cmd` is the one test run.
- Only the **dollar cap** is enforced on AgentRun's side. The 15-turn limit
  cannot be, because AgentRun does the turns.

### Which account gets a ticket

| Ticket                                      | Tier             | Model                                       |
| ------------------------------------------- | ---------------- | ------------------------------------------- |
| Routine `dev`, `design` and `qa` tickets    | `tier1_particle` | `particle/particle-1` (cheap), the ten accounts take turns |
| `orchestrator` tickets, and any ticket that already failed once | `tier2_openai` | `openai/gpt-6.2-sol` (accounts 1-5) or `openai/gpt-6.2-astra` (accounts 6-10) |

A ticket that needs the stronger tier never drops to the cheap one; if those
accounts are all busy or resting it waits, and cheaper tickets behind it carry
on.

**What happens when an account stops.** On a rate limit (HTTP 429) or when its
daily budget for that tier is reached, the account is parked (resting, or paused
until the next day, UTC) and the same ticket carries on with the next healthy
account of the same tier within about a second.

### Spending limits

Before a request or a run starts, Atrui sets aside its cost in the ledger and
refuses it if that would pass a limit, so a limit can never be overshot. For an
`openai_compatible` account the amount set aside is the worst case of each
request. For an `agentrun` account it is the **run's cap**: Atrui takes up to
the tier's `run_cap_usd` (or the 15-turn, $1.00 breaker, whichever is smaller),
or whatever room the day has left if that is less, as long as it is at least
about two cents. When the run ends, the real cost AgentRun reports replaces the
amount set aside, and a cost AgentRun does not report is booked at the whole cap
(never as zero). A small `run_cap_usd` is what lets several runs share one
account's cheap tier at the same time.

Limits, all in `swarm/seats.yaml`:

| Limit                          | Shipped value                                                   |
| ------------------------------ | --------------------------------------------------------------- |
| Each account, `tier1_particle` | $1.00 a day (ten accounts: $10 a day)                           |
| Each account, `tier2_openai`   | $5.00 a day (ten accounts: $50 a day)                           |
| Each account, all tiers        | $6.00 a day, $600 in all                                        |
| All accounts together          | **$60.00 a day** (`global_daily_budget_usd`), $6,000 in all     |
| Sleep line                     | at 95% of the day ($57.00) every account sleeps until midnight UTC |
| One run (safety breaker)       | at most 15 turns and $1.00, then it is stopped and you are alerted |
| One AgentRun run               | at most the tier's `run_cap_usd`                                |

A day is a UTC day. The sleep line is checked before every start, so after
$57.00 nothing new starts until midnight, and even work already in flight
cannot take the day past $60.00. (60 x 90 days is $5,400, so the daily caps
leave about $600 of the $6,000 grant unspent; raise the caps if you want all of
it.)

**Workers and tests.** Each account takes at most 3 tickets at once (10 x 3 = 30
slots). Atrui starts up to **24 workers**, a burst across the ten accounts.
Running `go test -race` many times at once can use all of a machine's memory, so
test commands (the merge gate and, for `openai_compatible` accounts, the agent's
own checks) wait in a queue of **4 at a time** (`--max-concurrent-tests`).
AgentRun runs do not run tests on your machine at all, apart from the merge
gate. Agents run through Codex or Claude seats run their own tests and are not
covered by this limit.

**The `openai_compatible` agent.** It starts with the ticket, its file scope and
a short summary of `SPEC.md`, and can read other project files one piece at a
time when it needs them. It can only change files inside the ticket's scope, and
every request stays under 8,000 tokens (older tool output is trimmed to make
room). The length of each answer is sent as `max_completion_tokens`; a server
that only knows `max_tokens` is detected on the first request and handled
automatically.

> **Check the prices.** Atrui only knows the prices you give it, and the limits
> are enforced on them. The prices in `swarm/seats.yaml` are AgentRun's list
> prices as found in its own price catalog on 2026-12-02 (US dollars per million
> tokens: `particle-1` 0.25 in / 0.03 cached / 1.00 out; `gpt-6.2-sol` 2 / 0.10 /
> 10; `gpt-6.2-astra` 8 / 0.40 / 40). For AgentRun accounts the dollar cost
> AgentRun reports is what is booked, so these matter mainly for estimates;
> re-check them against your own AgentRun price list before a long run.

The dashboard shows each account's money left today, its average spend per day,
how many days the total budget lasts at that pace, and which tier each running
ticket is using.

## Agent commands, stage branch, many projects, terminal view

This part is about what happens while `atrui start` is running.

### Commands the agents use

While the daemon runs, every agent it starts can type these. They reach the
daemon through a private socket (`~/.atrui/agent.sock`, readable only by you)
and answer at once. If the daemon is not running they say so clearly, and the
agent can carry on without them.

Only those commands are served on that socket. The things that act on your
behalf rather than for a task — submitting an answer on the screen, for one —
are served on a second socket, `~/.atrui/control.sock`, whose path is never
given to an agent. A test run inside the project therefore cannot press the
screen's buttons. Set `ATRUI_SOCK` or `ATRUI_CONTROL_SOCK` to move either one.

| Command | What it does |
| --- | --- |
| `atrui contract <package>` | Prints the public interface of a package (what its `interface.go` offers). If no daemon is running it reads the file directly. |
| `atrui lock <filepath>` | Says whether another ticket is working on that file. |
| `atrui emit <event> "<message>"` | Writes a note into the event log. |
| `atrui ping --ask "<question>"` | Asks the orchestrator (the cheap `particle-1` model). It may add prerequisite tickets. With no daemon or no free account it says so immediately. |
| `atrui done --msg "<summary>"` | Checks the finished work (`gofmt`, `go vet` for Go projects, and the ticket's acceptance command). The summary must be at most 12 words. |

Agents know who they are from the `ATRUI_TICKET` and `ATRUI_PROJECT` settings
Atrui gives them. Nobody can answer an agent's questions while it works, so
agents never wait for a person.

About speed: "sub-millisecond" means the time the daemon spends handling one of
these requests (it is measured and returned with each answer). Starting the
`atrui` program itself costs a few more milliseconds that Atrui cannot remove.

### Stage branch and promotion

Finished tickets are no longer merged straight into `main`. Each one is checked
(the acceptance command, plus a refusal of empty changes, stub markers such as
`TODO`, files outside the ticket's scope, and a test the agent saw fail and
never fixed) and then lands on a local branch called `stage`. If the project
has a remote called `origin`, `stage` is pushed there after every landing.
After every 10 verified commits Atrui opens a **pull request** from `stage` to
`main` using the `gh` program. A person merges it. Only a project that sets
`promote: merge` in `~/.atrui/projects.yaml` has Atrui merge that pull request
too. Nothing is ever pushed to `main` directly. Use `atrui start --no-stage` for
the old behaviour (merge straight into `main`, locally).

### Roles, models and the prompt cache

- The **orchestrator** is `particle-1` (the cheap tier). It cuts goals into
  tickets of one or two files, answers questions from workers and keeps notes.
- **Workers** use the Sol model of the brain tier. Astra is only used for
  complex tickets (`"complex": true`) in a `moonshot` project, or when a
  project is behind its daily spending target.
- Workers answer in at most 2048 tokens, write no explanations, and use medium
  reasoning (high for complex tickets and retries). The hosted AgentRun API has
  no confirmed reasoning setting yet, so there the level is only sent as an
  instruction.
- Every worker prompt starts with the same text: the worker rules, an optional
  rules file from a local path you configure (`rules_path`), `SPEC.md`,
  `BRAND_KIT.md` and the public interface of every package, padded to a whole
  number of 128-token blocks (an estimate). Earlier parts of a conversation are
  never rewritten, and each package has its own cache key. This lets the AI
  provider reuse what it has already read at a lower price. A 92 to 97 percent
  cache hit rate is a target that Atrui measures and shows; it is not a promise.

### Many projects at once

```text
atrui project add ~/code/shop --daily-budget 20 --mode standard
atrui project add ~/code/game --daily-budget 25 --mode moonshot
atrui project list
atrui project remove game
```

### What each project is for

`atrui projects` prints how many projects there are and, for each one, what it
is for, what it is made of, how many goals it has had and what the last 24
hours cost (split into money behind commits, wasted money and money set aside).
It reads only local files and the event log, so it is free.

Atrui works out a project's purpose by itself, with no model call: the first
paragraph of `README.md` (or the description in `package.json`, `Cargo.toml` or
`pyproject.toml`) and the tools it finds (Go, pnpm, Rust, and so on). To say it
in your own words, write `.atrui/about.md` (up to 2,000 characters); it wins over
the guess. The result is saved in `.atrui/profile.json` and put at the very
front of every agent's instructions, before the task. It only changes when the
project's description changes, so the provider's cache keeps working.

### What a project learns from failures

When a task fails, Atrui writes one plain sentence about it into
`.atrui/lessons.jsonl` in that project (a long key-like string is hidden first).
The same failure twice is counted, not repeated. When something helps (the
rescue question finds the real obstacle, or a later try passes after the agent
was shown the failure) that is written next to it. Before a goal is planned and
before each task starts, Atrui picks the few lessons that share words with the
work, up to 1 KB, and adds them to the instructions under "Lessons from earlier
work on this project". Trouble with the computer itself (a missing tool) is
shown to every task. Network blips are not recorded. No model is called.

```text
atrui lessons                 list what was learned
atrui lessons forget <id>     delete one that is wrong or out of date
```

A project keeps its best 100 lessons (ones with a known fix first). The file is
plain text; you can also edit or delete it by hand, and `.atrui/` should stay out
of git.

The list lives in `~/.atrui/projects.yaml` (or `$ATRUI_HOME/projects.yaml`).
One daemon runs one work loop per project. They all spend from the same
accounts and the same ledger. Each project has its own daily budget, which can
never push the total past the global limit ($60 a day in the shipped roster).
Run `atrui start` from the folder that holds the shared `swarm/seats.yaml`.
When a project finishes all its tickets, a verified summary is added to its
`PORTFOLIO.md`.

Groundbox (isolated QA sandboxes) is not built yet. `groundbox: true` in a
project is accepted but does nothing.

### The live swarm

The **Swarm** view (`4` in the terminal, the Swarm tab on the dashboard) shows
every running agent and what the agents say to each other. It is built from
events on the bus, so anything that publishes them shows up:

| Event | When it is published | Data |
| --- | --- | --- |
| `agent_spawned` | a worker starts on a task | `role`, `model`, `account`, `files` |
| `agent_collab` | the orchestrator assigns work, or `atrui contract`, `lock`, `ping` or `done` is used, or QA gives a verdict | `from`, `to` (and the message) |
| `agent_stream` | the agent writes a file or runs the checks | `kind` (`file`, `check`, `step`), `path`, `added`, `removed`, `done`, `ok`, `tail` |
| `agent_finished` | the worker's run ends, however it ended | |

Gateway and AgentRun runs report their own file writes and checks through
`harness.Request.OnProgress`. Codex and Claude run as separate programs, so for
them the worktree is looked at every two seconds and each change is reported.
The browser listens to `/api/swarm/stream` (server-sent events: the whole
picture is sent on every change, so a missed message heals itself); the same
data is also in `/api/status` under `swarm`. A finished agent stays on screen
for 45 seconds. The viewer role can watch; nothing on this view changes anything.

The web map is drawn from the same data. The orchestrator's name and model come
from the first project's roster (the cheap tier's model, or "Particle-1" when
there is none), and it pulses while any agent works or it spoke in the last ten
seconds. A line between two boxes lights up for eight seconds after each
`agent_collab` message between them; the QA step and the Stage branch are drawn
as their own boxes, and a merge verdict is a message from QA to Stage. The
terminal's `r` key replays from `SwarmView.History`, which holds the last twelve
finished agents with twenty stream lines each. The history is sent only in
`/api/status` for the terminal, not in the browser's live stream. Replay is
read-only and runs on the screen's own clock, so it changes nothing in the
daemon.

### Replay, presence, safety controls and Remy.plus

**Replay.** Every goal's key moments are saved as keyframes in
`.atrui/timeline.db` (SQLite, beside the event log): plan, planned, spawn,
collab, file, test start, test, step, finish, merged, failed, completed. The
recorder listens to the same bus events the swarm view uses. A goal keeps at
most 3000 keyframes; past that only the milestones are kept, so a very long
build cannot grow the file without limit. `GET /api/goals/{id}/replay` returns
the frames with times already compressed (pauses longer than a few seconds are
capped); the page plays them with its own clock at 1x/5x/20x. Keyframes carry
paths, line counts and the tail of test output, never file contents.

**Presence.** `POST /api/presence` (every four seconds from the page) reports
that someone is looking, and which goal they have open; `GET /api/presence`
lists who has done so in the last 20 seconds. It is kept in memory only. A
person is known by their invite's label (`atrui share --label`), the owner by
`git config user.name`; goals and undo/ship actions carry that name in `by`. The
"cursor" is the open goal, not the pointer position.

**Safety controls.** `POST /api/goals/{id}/rollback` and `/ship`, for owners and
collaborators, with the same same-origin JSON check as adding a goal. Rollback
uses `blackboard.Board.RevertCommits`: all the goal's commits (found from the
`ticket.merged` events) are reverted, newest first, on a temporary branch in a
temporary worktree, into one commit, and only a clean result is moved onto the
branch (`stage`, or `main` with `--no-stage`). Ship cherry-picks the goal's
commits, oldest first, onto a new `atrui/ship-<goal>` branch from `origin/main`,
pushes it and opens a pull request with `gh`; it never pushes to `main`. If the
commits depend on earlier work that is only on stage, it stops and says so.
`goal.completed`, `goal.rolledback` and `goal.shipped` are published on the bus.
A goal's preview is set when its last task merges: `preview_cmd` (in
`projects.yaml`) runs in a fresh detached worktree of the goal's newest commit
with `ATRUI_GOAL`, `ATRUI_COMMIT` and `ATRUI_PROJECT` set, for up to five minutes;
the last `http(s)` address in its output is the link. `preview_url` is a fixed
address where `{goal}` and `{commit}` are filled in. Only `http` and `https`
addresses are ever shown as links.

**Remy.plus endpoints.** Both require `Authorization: Bearer <invite token>`
(a token in the address or a cookie is refused here, so a browser cannot be made
to call them), except for the owner on this computer.

- `POST /api/v1/remy/dispatch` (collaborator or owner) takes
  `{"text": "...", "project": "optional", "request_id": "optional"}` and answers
  `202 {"ok": true, "goal_id", "project", "title", "status": "planning", "message"}`.
  The same `request_id` from the same caller within ten minutes returns the first
  answer and starts nothing new, so a retry after a lost reply is safe.
- `GET /api/v1/remy/digest[?goal=<id>][&project=<name>]` (any invite) answers
  with `summary` and `speech` (deterministic text built from the dashboard's own
  numbers, no model involved), `progress` counts, tasks and commits for one goal
  or the latest ten goals, the preview and ship links, and today's spending.
  Spending is not broken down per goal.

### The relay

`atrui relay` keeps one outgoing WebSocket open to a relay server; the relay hands
each visitor's web request to it, and the answer streams back (live pages such as
the swarm stream keep working). Nothing listens on the internet from your
computer.

```bash
atrui relay                              # default https://app.atrui.tech
atrui relay --url https://relay.example  # a relay you run
```

The first run creates a private room key in `.atrui/relay.json` (mode 0600; the
folder is ignored by git). The room's public name is a hash of that key, so the
relay keeps no list of accounts and nobody can take over a room that is in use.
The key is sent to the relay when connecting, so the relay operator could
impersonate your room: another reason to use a relay you trust. `atrui share`
prints a second link for the relay's address while it is known.

#### Six-digit codes

`atrui share --code` makes an invite as usual, then sends it to the relay
(`POST /pair`, with the same room secret and registration key as `/connect`),
which hands back six digits. A visitor types them on the relay's home page, which
calls `POST /pair/redeem` and is sent to `/r/<room>/?token=<invite>`; the
dashboard then keeps the invite in its cookie as for any other link.

Six digits are only a million possibilities, so the safety is in the limits, which
are the same on the Go relay (`internal/relay/impl_pairing.go`) and on the
Cloudflare Worker (`relay-worker/src/index.js`, class `Pairing`):

- a code works **once** and for **ten minutes** at most;
- one visitor may type **five** wrong codes in ten minutes, then must wait;
- the relay as a whole accepts **thirty** wrong codes a minute, then asks
  everyone to wait, so guessing from many addresses does not help;
- a computer may hold twenty open codes, the relay a thousand.

The relay holds the invite token while a code is open, and forgets it when the code
is used or runs out. A relay can already read the traffic, so this adds no new
trust, but it is one more reason to use a relay you trust.

What the relay can and cannot do:

- It **cannot** let anyone in. The tunnel always marks forwarded requests with
  `X-Forwarded-For`, and the dashboard treats any such request as a stranger who
  needs an invite, even though the tunnel itself runs on the owner's computer.
- It **can** read and change the traffic, because the traffic is not end-to-end
  encrypted. Run your own relay, or use one you trust.
- In the default folder mode (`https://relay/r/<room>/`) every room shares one
  web origin, and the dashboard's cookie is limited to the room's folder. A
  hostile room could still run script that calls another room using a visitor's
  cookie, so a relay shared by strangers should use `--subdomains`
  (`<room>.relay.example`, needs wildcard DNS and a wildcard certificate), which
  gives every room its own origin.

Hosting a relay: `atrui serve-relay [--addr :8080] [--public-url https://...]
[--subdomains] [--register-key KEY] [--max-rooms N] [--trust-proxy]`. It reads
`$PORT` for the address, `ATRUI_RELAY_PUBLIC_URL`, `ATRUI_RELAY_SUBDOMAINS=1`
and `ATRUI_RELAY_KEY` (computers then pass the same key with `--key` or
`ATRUI_RELAY_KEY`). The repository's `Procfile` runs it on Heroku. Limits: 64
open requests per room, 1 MiB per request, 1000 rooms.

Add `--trust-proxy` (`ATRUI_RELAY_TRUST_PROXY=1`) **only** when the relay sits
behind a proxy you control, such as Cloudflare or nginx. It tells the relay to
believe the `X-Forwarded-For` header, which is how the wrong-code limit tells
visitors apart; on a relay reached directly, that header is whatever the caller
typed, so it is ignored and each visitor is counted by its connection instead.

The relay always answers over HTTPS when it is configured with an `https`
`--public-url`: it sends `Strict-Transport-Security` and marks every cookie
`Secure`, so a session cannot be replayed over plain HTTP.

### The terminal view and the Wrapped scorecard

Typing `atrui` on its own in a terminal starts the daemon with a full-screen
view (as does `atrui start`; add `--headless` for plain text, which is also what
you get when output goes to a file or a pipe). It has four views: **Workspace**,
**Providers**, **Projects** and **Swarm**. Press
`1`, `2`, `3`, `4` or Tab to switch, `q` to quit (this also stops the daemon). Press
`:` to type a command: `:goal <text>` has the orchestrator cut a goal into
tickets, `:budget <project> <dollars>` changes a project's daily limit until
restart, and `:project add|list|remove` edits the project list (changes apply
after a restart).

The same screen and the dashboard on `http://localhost:28784` show the **Wrapped**
scorecard for the last 24 hours, worked out from recorded events only: cache hit
percentage, cost per commit, commits per hour, the share of tickets merged on
the first attempt, lines added and removed, and spending per project. A figure
with no data says "no data yet" instead of showing zero.

## Tickets

`swarm/TASKS.jsonl` has one ticket per line:

```json
{"id":"T-1","title":"Add retry to uploads","description":"Retry a failed upload twice.","role":"dev","status":"todo","file_scope":["internal/upload/"],"acceptance_cmd":"go test ./internal/upload/","depends_on":[]}
```

- `file_scope`: the only files or folders the agent may change. Changes outside
  it fail the ticket. Tickets with overlapping scopes never run at the same time.
- `acceptance_cmd`: a shell command that must exit 0 before the work is merged.
- `depends_on`: ticket IDs that must be `done` first.
- `complex`: optional; marks a hard ticket that may be sent to the stronger
  model in moonshot or catch-up mode.

## The test command for goals

Every task planned from a goal must pass your project's tests before it is
merged. Atrui works the command out from the project: `go vet ./... && go test
./...` for Go, `pnpm test`, `yarn test` or `npm test --silent` for JavaScript
(by lockfile), `cargo test --workspace --message-format=short` for Rust (see
"Rust and WebAssembly" below). A JavaScript task also gets a
frozen install of its dependencies first, because a new git worktree has none.

Before it plans a goal (the first paid step), Atrui runs that command once on
your project as it stands. If the tests already fail, or cannot start because
Node, pnpm or the dependencies are missing, the goal stops with a plain
sentence and nothing is spent. A commit whose tests passed is not run again.

To use a different command (a test that needs a screen or a browser, or a full
run that takes too long), write it on one line into `.atrui/test-cmd` in the
project folder:

```
echo 'pnpm vitest run --exclude "**/serve-link.test.ts"' > .atrui/test-cmd
```

It replaces the detected command for every task and for that first check.
Try it by hand first: it must pass on your own checkout.

### Large projects: quick checks per task, the full suite before a push

Running every test for every task is slow when a project has thousands of tests.
For a project with **more than 500 tests** (counted from its test files), Atrui
checks each task quickly and runs the whole suite once before anything leaves
your computer:

- **Each task** is checked with the tests near its own files. For a Go project
  that is `go vet` and `go test` on the packages the task's files are in. For
  other projects, write the quick command yourself in `.atrui/quick-cmd`; a
  `{files}` in it stands for the task's files, for example
  `pnpm exec vitest related --run {files}`. A project with a `quick-cmd` is
  quick-checked whatever its size.
- **Before a push** the project's full command runs on the `stage` branch in a
  private checkout kept in `.atrui/verify` (so installed dependencies stay
  warm). Merges that land while it runs are covered by the next single run.
  Stage is pushed, and pull requests opened, only for a commit whose full run
  passed. This is on only when stage is in use (not with `--no-stage`).
- **If the full run fails**, Atrui halves the new commits to find the one that
  broke it, undoes just that commit on stage with a new commit, puts its task
  back on the queue (the try still counts, so it cannot loop), writes a lesson
  and tells you. Nothing is pushed until stage passes.

To turn it off, put the word `off` in `.atrui/quick-cmd`. A project that has its
own `.atrui/test-cmd` is left as it is unless it also has a `quick-cmd`.

### Rust and WebAssembly

A folder with a `Cargo.toml` is a Rust project. Atrui recognises a **Cargo
workspace** (a `[workspace]` table, several crates built together) and a
**WebAssembly** project (`wasm32` or `wasm-bindgen` in its settings, its
`.cargo/config.toml`, its toolchain file or one of its crates), and shows both
in the project's "what it is for" line.

- **Full runs:** `cargo test --workspace --message-format=short` for tests and
  `cargo build --workspace --message-format=short` for the build the final
  quality check runs. The short format prints each compiler problem on one
  line. A single crate uses the same commands. A crate for the browser that does
  not build for it by default is also built with
  `--target wasm32-unknown-unknown`.
- **WebAssembly tests:** if `.cargo/config.toml` makes `wasm32` the default
  target and names no `runner`, `cargo test` cannot run on this computer, so
  Atrui compiles everything including the tests (`cargo check --workspace
  --all-targets`) instead. Set up a runner (for example
  `wasm-bindgen-test-runner`), or write your own command in `.atrui/test-cmd`,
  to run the tests for real.
- **Quick checks per task:** in a workspace each task is tested on just its own
  crates (`cargo test -p <crate> ...`), found from the nearest `Cargo.toml` above
  each of the task's files. For your own quick command, `{pkg}` stands for those
  crate names and `-p {pkg}` becomes one `-p` per crate, for example
  `.atrui/quick-cmd` containing `cargo test -p {pkg}`. A task whose files belong
  to no crate keeps the full command.
- **Failures:** the failing line Atrui shows and remembers is the first compiler
  error (with its `E0425`-style code, never the closing "could not compile") or
  the first failed test. Two different compiler errors are never mistaken for
  one error repeated, and the same error on a different line still counts as a
  repeat, so a task stops early only when it is truly stuck. Lessons use the
  same line.

### Choosing the model for some work

Most work starts on the cheap model and climbs when a try fails. Some work is
worth the strongest model from the start: a physics step, a shader, rendering
code. Two ways to say so; both only raise the model, never lower it, so a
retry still climbs.

- **For one goal:** write `tier:astra` (or `tier:sol`, `tier:particle`) anywhere
  in the goal, for example `Add rigid body physics tier:astra`. Every task of that
  goal, including later waves, starts on that tier.
- **For a whole project:** `.atrui/tiers`, one rule per line, a tier then the
  words that call for it:

  ```
  astra: graphics, physics, shader, engine
  sol: auth, payments
  ```

  A task matches when one of the words is in its title, its role or the names of
  its files (`src/physics/body.rs` matches `physics`; `shaders` matches
  `shader`; `engineering` does not match `engine`). Boilerplate and wiring match
  nothing and stay on the cheap tier. If a roster has no account for the chosen
  tier, the work goes to the next one down that exists, as always.

### How fast the agents' commands are

`atrui contract`, `lock`, `ping` and the other agent commands talk to the
running program over a local socket. The promise is that a whole round trip
(connect, ask, answer, hang up) takes under half a millisecond (0.5 ms). It is
checked, not just claimed:

```
go test -run xxx -bench 'SocketIPC' ./internal/bus
go test -run xxx -bench 'ContractRegistry' ./internal/contract
```

Both benchmarks stop with an error if the 95th percentile reaches 500 µs, and
ordinary `go test` runs the same check (skipped under `-race`, which slows
everything down and measures nothing real). The running program also times its
own socket every few seconds. `atrui status` shows `IPC:` with the typical (p50)
and slow-end (p95) round trip measured at that moment, and the dashboard shows
the same in its footer once there is a measurement.

### Planning and money while tests run

A goal is planned **while** the project's first test run is going; its tasks are
put on the queue only once those tests have passed. If they fail, the goal stops
as before and only the planner's few cents were spent.

Money that is only set aside for a run (AgentRun holds $1 for a run that costs a
few cents) counts against the daily limits at $0.15, not $1, so a $3 daily tier
budget does not cap you at three runs at once. Money that has really been spent
always counts in full, and an account's total balance is still checked against
the full hold.

### Goals that run in waves until they are really done

A goal is not finished when its first tasks have merged. Atrui works in
**waves**: build, audit, plan the next wave, build again.

1. **Audit.** When every task of a wave is over, the strong model (the
   orchestrator's brain tier, at most $0.25 and 900 tokens a question) reads
   your goal, any `@file` you attached (such as `@SPEC.md`), the files the goal
   changed, the state of every task (including why a stuck one is stuck) and the
   result of the project's build and full test run. It answers `COMPLETE` or
   lists the smallest missing, unwired or failing pieces. Those become the next
   wave.
2. **Final quality check.** Before a goal counts as done, Atrui checks, without
   asking a model: the build passes (`go build ./...`, `npm run build`,
   `cargo build`), the whole test suite passes, there are no `TODO`, `FIXME`,
   "not implemented", "lorem ipsum" or "coming soon" marks left in what the
   goal added, no new screen or component that nothing uses, and no warnings
   (two rounds are spent on warnings at most, since some are not yours to fix).
   Then the strong model reviews what it found. Anything it rejects becomes
   concrete `Fix: ...` tasks in the next wave; the goal is not marked done, and
   "Ship to main" and "Roll back" stay unavailable until it is.
3. **Stopping and waiting.** The loop stops and asks a person when a wave built
   nothing, when the same tasks keep coming back, when the reviewer's answer
   cannot be read three times in a row, or after `--max-waves` rounds (default
   15). It *pauses* (and carries on by itself, trying every two minutes) when a
   provider is away, a daily budget is used up or a circuit breaker is holding
   the goal; the budget returns at midnight UTC.
4. **Restarts.** The wave, the phase and every task are saved on disk
   (`.atrui/goals.jsonl` and the ticket board), so restarting `atrui` carries an
   open goal on from where it was. A goal that was still being planned when
   the program stopped is closed with a note, since its plan lived only in
   memory; send it again. Without any provider that can be asked questions, the
   loop still runs the project's own checks (build, tests, leftovers, unused
   components) and nothing else.

The terminal and the dashboard show one line under each goal, for example
`Wave 3 · 18 tasks merged · Auditing remaining gaps…`.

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
| `DISCORD_ALLOWED_USER_IDS`  | who may answer, comma separated (see below)            |
| `TELEGRAM_ALLOWED_USER_IDS` | same, for Telegram                                    |

You are alerted when a ticket fails three times in a row and when every ticket
is done. Reply to an alert with a message containing `retry` to put a blocked
ticket back on the queue.

A reply is an instruction, so the swarm has to know whose reply counts. In a
private chat with the bot the only person who can answer is you, and nothing
needs setting. In a Discord server or a Telegram group anyone present can type
`cancel`, so list yourself and anyone else you trust: set
`DISCORD_ALLOWED_USER_IDS` (Discord user IDs) or `TELEGRAM_ALLOWED_USER_IDS`
(Telegram user IDs) to a comma-separated list. Replies from anyone not on the
list are ignored, exactly like a bot's own echo. To find your ID, enable
Discord's developer mode and use "Copy User ID", or ask
[@userinfobot](https://t.me/userinfobot) on Telegram.

### A running log in Discord

Alerts only speak up when something needs you. For every step, set
`ATRUI_LOG_WEBHOOK_URL` to a Discord webhook address. It needs no other
setting, and it can point at a different channel from the alerts.

The log has the same sentences as the workspace, each marked with the project's
name. Lines are grouped into one message every few seconds. Nothing in it can
ping anyone. The first line of an error is quoted, with long key-like strings
and passwords inside addresses hidden. If Discord cannot be reached, up to 300
lines wait and are sent later.

## Running it on a server

For a machine that should keep working while you are away (a home server, a
small VPS), run Atrui as a background service instead of in a terminal.

1. Build it and set it up once, as the user that will run it:
   `CGO_ENABLED=0 go build -o bin/atrui ./cmd/atrui`, then `atrui init`, fill in
   `.env` and run `chmod 600 .env` so only you can read your keys.
2. Make sure the project folder is a git repository on branch `main`.
3. Pick how finished work is delivered. `--no-stage` merges each passing ticket
   straight into `main`. Without it, work goes to a `stage` branch that is
   pushed to GitHub, which needs the server to be logged in (`gh auth login`).
4. Install the service file `deploy/atrui.service` (the comments at its top
   list the commands), after changing the user and the two paths in it.

The dashboard listens on `127.0.0.1:28784` by default, so only this computer
can reach it (the next free port when another program has 28784; it prints the
address it chose, and `--addr` picks one yourself). To open it from elsewhere on
your network, start it with `--addr :28784` and keep the computer behind a
firewall; to reach a remote server safely, leave the default and use an SSH
tunnel (`ssh -L 28784:127.0.0.1:28784 you@server`), then open
`http://localhost:28784`. The computer it runs on is always the owner; anyone
else needs an invite link made with `atrui share` (look-only, or
`--collaborator` to let them add goals).

Money is tracked in `.atrui/pool.db`. When a run ends, AgentRun may take a few
minutes to say what it really cost; until then the run's spending cap counts
against the budget, and Atrui replaces it with the real figure by itself. Keep
the file when you restart. Deleting it forgets what was spent today.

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
| `internal/harness`   | Runs Codex, Claude, OpenCode, an OpenAI-compatible API account or AgentRun Cloud; detects rate limits and enforces run limits |
| `internal/blackboard`| Ticket queue, acceptance gate, fast-forward merge, revert         |
| `internal/notify`    | Discord and Telegram alerts with two-way replies                  |
| `internal/web`       | The console: embedded app, JSON and SSE API, goals and controls, invite and passcode access |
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
- The dashboard listens on `127.0.0.1` by default, so other machines cannot
  reach it at all. Widening it is a deliberate `atrui start --addr :28784`. The
  local computer is the owner; every other visitor needs an invite token
  (viewer: look only, collaborator: can also add goals), which expires and can
  be revoked (`atrui share --revoke`). Anyone with a link can read your
  project's feed and diffs, so share it only with people you trust.

## Status and limits

- The relay, replay, presence, safety controls, preview links and the Remy.plus
  endpoints are tested with in-process fakes (a relay on a local test server, a
  real git repository with a local bare remote, `gh` replaced by a recorder).
  They have not been run against a live relay host (app.atrui.tech or Heroku), a
  real GitHub pull request, a real preview deploy or the live Remy.plus service.

- Not yet exercised against live Codex/Claude accounts, live API accounts
  (including AgentRun Cloud, whose routes were taken from its source, not from a
  live call) or live chat services. The Claude flags and the Codex reasoning
  setting still need confirming. See "Not yet confirmed with a live key" above.
- Check the prices and model names in `swarm/seats.yaml` against your provider
  before a long run.
- A run stopped by the safety breaker counts as a failed attempt, so its retry
  moves to the stronger (more expensive) tier. The 15-turn and $1.00 limits are
  per attempt, shared across account switches, not per ticket across attempts.
- The OpenCode runner has not been run against a real OpenCode install and does
  not keep separate logins per seat.
- A seat without a login folder fails tickets like any other error; run
  `atrui seats login <id>` first.
- While running, `swarm/TASKS.jsonl` is updated in place, so git shows it as
  modified.

- The stage branch, many-project mode and terminal view have mostly been tested
  with stand-in services and local test repositories: no live `gh` pull
  request, no live push, no real AgentRun reasoning field. `atrui done` checks the work and records the commit message; the
  merge itself follows when the agent's run ends. With several projects, each
  project gets its own set of workers; the shared accounts decide how many run
  at once.

## License

[MIT](LICENSE)
