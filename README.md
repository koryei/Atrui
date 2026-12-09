<p align="center"><img src="docs/images/logo.svg" alt="Atrui" width="96" height="96"></p>

# Atrui

**Tell it what you want built. It plans the work, builds it, tests it and
commits it, while you watch.**

Atrui is a free, open-source program that runs on your own computer. You type
a goal in plain English, for example *"add a sign-in page like @DESIGN.md"*.
Atrui splits the goal into small tasks, hands each one to an AI worker in its
own safe copy of your project, runs your tests, and saves the finished work as
clean commits in git. It never touches your main branch with work that fails
its tests.

It works with the AI services you already pay for, and it can spread the work
across several accounts so a rate limit never stops you.

## Quickstart

**1. Install it**

```bash
curl -fsSL https://atrui.tech/install.sh | sh
```

That puts one program, `atrui`, in `/usr/local/bin` (or `~/.local/bin` when
that folder is not writable). It works on macOS and Linux, on 64-bit Intel and
ARM computers, and installs nothing else.

If you already have [Go](https://go.dev/dl/) 1.26 or newer, you can build it
yourself instead:

```bash
go install github.com/koryei/atrui/cmd/atrui@latest
```

You also need [git](https://git-scm.com/), which Atrui uses to save finished
work.

**2. Run `atrui` in your project**

```bash
cd my-project      # a git project, on the main branch
atrui
```

The first time, Atrui helps you connect an AI service:

- If your project's `.env` file already holds keys (for example
  `OPENAI_API_KEY`, `ANTHROPIC_API_KEY`, `OPENROUTER_API_KEY` or
  `AGENTRUN_KEY_1`), Atrui finds them, checks that they work, and connects them
  without asking you anything.
- Otherwise a short guide asks which service you use, checks your key and says
  in plain words whether it worked. It takes about ten seconds.

**3. Type your goal**

```text
What do you want to build?
› add a sign-in page that follows @DESIGN.md
```

Press Enter. That is all. Atrui plans the tasks, starts working, and shows you
what is happening as it goes.

## What you see

Atrui opens a full-screen workspace with four views. Press `1`, `2` or `3`
(or Tab) to move between them.

| View | What it shows |
| --- | --- |
| **1 Workspace** | Your goals on the left, each split into tasks. A live feed on the right, in plain sentences. The prompt is always at the bottom. |
| **2 Providers** | Which AI services are connected, how much you have spent today against your daily limit, what is working right now, and `+` to connect another. |
| **3 Projects** | Switch between projects, and make a link so a teammate can watch. |
| **4 Swarm** | Every AI worker at work, side by side, and the messages they send each other. |

![The Atrui workspace in the terminal: goals and their tasks on the left, a plain-English feed on the right, the prompt at the bottom](docs/images/terminal-workspace.png)

The feed reads like this:

```text
14:02  › Planned 5 tasks
14:02  • Building “Add the login form”
14:04  • $0.14 spent on “Add the login form”
14:04  ✓ Tests passed • Committed “Add the login form”
```

Errors and other technical text stay hidden so the feed stays calm. Press
`ctrl+d` to show the details behind a line when you want them.

### The other two views

**Providers** shows what is connected, today's spending against the limit, and
what each connection is doing right now. Press `+` to connect another.

![The Providers view: connected services, a spending bar and what each one is doing](docs/images/terminal-providers.png)

**Projects** lists every project Atrui is working on, and is where you make a
share link.

![The Projects view: your projects and the share-link keys](docs/images/terminal-projects.png)

**Swarm** is a live control room. A bar across the top shows the orchestrator,
the planner that hands out the work, and whether the screen is live. Under it
every running worker, in every project, has its own pane, side by side: the file
it is editing right now with the lines added and removed, what it is doing, its
time and spending, and the hand-offs it has sent and received. Under the panes
you can read the workers talking: the orchestrator handing out a task, a worker
asking for another part's interface, a hand-off to the tester and the tester's
verdict. Press `p` to look at one project at a time, or all of them.

![The Swarm view: the orchestrator bar, four worker panes side by side and the messages between the workers](docs/images/terminal-swarm.png)

Press `r` to **replay** the recent past: it steps through 1x, 5x and 20x and then
back to live. The bar shows `REPLAY` and the moment being shown, and the panes
fill up again as the workers started, edited, tested and handed off. Replay
covers the workers that finished lately (the last dozen), not the whole history.

![The same view in replay at 5x: only what had happened by that moment is shown](docs/images/terminal-swarm-replay.png)

The first time you run `atrui` without any keys, a short guide connects a
service for you.

![The connect guide asking which service you use](docs/images/terminal-connect.png)

> These pictures show sample goals and sample spending, so you can see the
> layout without a real run. They are drawn by the real screen code.

## Attach files and links

Anything you mention in your goal is read and given to the planner and to every
task:

- `@SPEC.md`, `@docs/brand.md` or `@src/auth` attach a file, or list a folder.
  Only files inside your project can be attached, and anything that looks like
  a password or key is refused.
- A web address such as `https://example.com/design` is opened and its text is
  attached. Addresses on private networks are never opened.

If a file name does not exist, Atrui tells you right away instead of guessing.

## When is a goal finished?

A goal is not finished when its first tasks are saved. Atrui works in waves:
it builds a set of tasks, then checks the result (builds the project, runs the
whole test suite, looks for leftovers such as "TODO" or "not implemented", and
asks a strong model whether anything is still missing). Any gap becomes the
next wave. Only when the final check passes does the goal count as finished,
and only then do **Ship to main** and **Rollback wave** unlock. Under the goal
you see one line such as `Wave 3 · 18 tasks merged · Auditing remaining gaps…`.

If a provider cannot answer, the goal waits and tries again. If a wave saves
nothing new, the goal stops and asks you what to do.

## Rust and other kinds of project

Atrui looks at what your project is made of and uses the right test command.
That includes Rust: a folder with a `Cargo.toml` (even a workspace of several
crates, or a WebAssembly project) is tested with `cargo test --workspace`, and
each task is first checked with just the crates it touched. Rust compiler
errors are read properly, so two different errors are never mistaken for the
same one. Details are in [Rust and WebAssembly](docs/ADVANCED.md#rust-and-webassembly).

## Choose the model for some work

By default cheap work goes to the cheap model and hard work to a stronger one.
To force a model for one goal, write `tier:astra`, `tier:sol` or
`tier:particle` anywhere in it, for example `Add rigid body physics tier:astra`.
To do it for a whole kind of work in one project, list words in
`.atrui/tiers`, such as `astra: graphics, physics, shader, engine`.

## The web dashboard

While Atrui runs, open <http://localhost:28784> (if another program already uses that port, Atrui takes the next free one and prints the exact address). It is the same workspace as the terminal, in a browser. The first page is the **Overview**, read top to bottom: the key numbers (agents working, commits, what needs you, spent today), the needs-you cards, charts of the last day, a searchable goals table and the latest activity. Opening a goal slides out a drawer on the right with its tasks and details; Escape closes it. The prompt bar at the bottom has two modes — **Talk** answers questions and steers the work, **Build** starts a goal. Type a goal, ask a question or answer what needs you, from your phone or another computer.

![The web workspace: goals on the left, the needs-you card and live feed in the middle, the prompt at the bottom](docs/images/web-workspace.png)

On a phone the goals and the details become sheets over the feed, opened from
the header.

<img src="docs/images/web-mobile.png" alt="The goals sheet on a phone" width="300">

For every finished task there is a **View change** button that shows exactly
what changed.

![The change viewer showing what one task added and removed](docs/images/web-changes.png)

The **Swarm** tab is a live map, and it updates without waiting for a refresh.
At the top the orchestrator sits in the middle with a pulse ring while it works.
Under it, the workers are grouped by project, each showing the file it is on, the
model it uses, its time and its spending. Dashed lines light up between two boxes
whenever one sends a message to the other, such as "Assigned", "Ready for
review" or "Merged", with the message floating on the line.

Below the map is a grid of small live terminals, one for each worker, scrolling
its edits (with lines added and removed) and test results as they happen. Click
one to open it full screen. The page only shows counts and test output, never
the code itself.

![The web Swarm tab: the topology map above the agent cards and the handoffs between them](docs/images/web-swarm.png)
<img src="docs/images/web-swarm-mobile.png" alt="The Swarm view on a phone" width="300">

The **Spend** tab has the budget, a card for each provider and the day's
scorecard; **Settings** holds a daily budget for each project. Raw technical
text stays behind a **Details** button.

![The web Spend view with the budget, a card for each provider and the day's scorecard](docs/images/web-spend.png)
![The web Settings view with a daily budget per project](docs/images/web-settings.png)

![A task's technical details, opened from the feed](docs/images/web-details.png)

### Share it with someone

```bash
atrui share                       # a look-only link
atrui share --collaborator        # they can also add goals
atrui share --code                # a six-digit code to type on the relay (needs `atrui relay`)
atrui share --list                # see who has a link
atrui share --revoke <id>         # stop a link working
```

You can also make a link from the Projects view (`s` for look-only, `a` for a
collaborator). Links expire after a week unless you choose otherwise. Opening
the dashboard on the same computer needs no link. From any other computer,
anyone without a link is refused, and anyone with one can see your project, so
send it only to people you trust.

If you set a six-digit passcode (`atrui passcode`), a browser with no link can
sign in with that code instead. Wrong codes are throttled, and anything reachable
from outside this computer should sit behind HTTPS - see `docs/DEPLOY.md`.

![The sign-in screen: one six-digit code field](docs/images/web-login.png)

### Watch a build again

Open a finished goal and press **Replay build**. Atrui saved the key moments of
the build (the plan, each helper starting, the messages between them, every file
edit, every test run and the final commit), and the player shows them again as a
time-lapse at 1x, 5x or 20x. Long pauses in the real build are shortened. The player shows counts and
test results, never the code itself.

![The replay player mid-build, at 5x](docs/images/web-replay.png)

### See who else is here

When you share your workspace with `atrui share --collaborator --label "Maya"`,
the header shows who is online, and a goal shows a small badge for each person
looking at it. Every goal is labelled with who asked for it, and so is every undo
or ship below. The badge shows which goal someone has open, not where their mouse
is. An invite with no label shows as "Guest".

### Undo a goal, or send it to main

Each finished goal has two buttons (visible to you and to collaborators, never to
look-only guests). Both ask you to tap twice, so a slip does not do anything.

- **Rollback wave** undoes every change the goal made, in one new commit. It is
  all or nothing: if later work builds on the goal, Atrui says so and changes
  nothing.
- **Ship to main** opens a pull request that holds only this goal's changes, so
  other goals still waiting do not go along with it. It needs a GitHub remote.
  If the project's `promote` setting is `merge`, the pull request is merged too.

![A finished goal with Ship to main, Roll back, its pull request and preview links and Replay build](docs/images/web-safety.png)

A goal that was sent to main cannot be undone from here (undo it on GitHub), and
a goal that was undone cannot be sent.

To get a **preview link** on finished goals, add one of these to the project in
`~/.atrui/projects.yaml`:

```yaml
projects:
  - name: my-site
    path: /Users/me/my-site
    preview_cmd: "vercel deploy --yes"        # runs on a fresh copy of the finished code
    # preview_url: "https://staging.example.com/?goal={goal}"   # or a fixed address
```

The last web address the command prints becomes an **Open preview** button.
Atrui does not install anything for you: the command has to do its own setup
(for example `npm ci && vercel deploy --yes`).

### Open it from your phone, anywhere

`atrui relay` connects your computer to a relay over an outgoing connection, so
you do not open a port or change your router. It prints an address you can open
from any browser; the dashboard still asks for an invite link, exactly as on your
home network.

```bash
atrui          # start Atrui as usual (in one window)
atrui relay    # in another: connect it (default relay: https://app.atrui.tech)
atrui share --collaborator   # now also prints the link that works from anywhere
atrui share --code           # or a six-digit code instead of a long link
```

A six-digit code is the easy way to let someone in: they open
`https://app.atrui.tech`, type the six digits, and land in your workspace. A code
works once and lasts ten minutes; the person it was made for keeps access for as
long as the invite behind it lasts (`--for`, a week by default). Anyone with a code
that has not been used yet can get in, so send it only to the person it is for.

Be honest with yourself about what a relay is: it is a middleman that can see the
traffic passing through it, because the traffic is not encrypted end to end. It
cannot let anyone in (that is still the invite's job), but use a relay you run
yourself or trust. To run your own: `atrui serve-relay` (it reads `$PORT`, so it
runs on Heroku with the included `Procfile`). Step-by-step hosting for the site
and the relay is in `docs/DEPLOY.md`; the details are in `docs/ADVANCED.md`.

### Let Remy.plus (or any helper) start and follow goals

Make a long-lived collaborator invite for the assistant, then it can call two
plain web addresses:

```bash
atrui share --collaborator --label Remy --for 0
curl -H "Authorization: Bearer <token>" -H "Content-Type: application/json" \
     -d '{"text":"Add a sign-in page","project":"my-site","request_id":"abc"}' \
     http://localhost:28784/api/v1/remy/dispatch
curl -H "Authorization: Bearer <token>" \
     "http://localhost:28784/api/v1/remy/digest?goal=<goal_id>"
```

The digest answers in plain sentences (a `summary`, and a shorter `speech` that
is comfortable to read aloud) along with the numbers behind them. Without
`goal=` it summarises the latest goals and today's spending.

## Connecting more services

Run `atrui connect` at any time, or press `+` in the Providers view. You can
connect:

- **AgentRun Cloud**: one or more API keys, pay per run.
- **OpenAI**: a ChatGPT plan through Codex, or an API key.
- **Anthropic**: a Claude plan through Claude Code, or an API key.
- **Any OpenAI-compatible service**: OpenRouter, DeepSeek, Mistral, Subq, a local
  Ollama, and so on. A `SUBQ_API_KEY` (or `MISTRAL_API_KEY`, and the like) in
  `.env` is picked up on its own.

Keys are saved in `.env`, which only you can read and which is kept out of git.
Atrui never puts a key in a commit, a log or a web page.

Planning a goal needs a pay-per-use connection (an API key or AgentRun). A
subscription login on its own can run tasks you write by hand, but cannot plan
new goals.

## Spending limits

Every connection has a daily limit. Atrui reserves money before each run and
refuses to go past the limit, so a bad day cannot turn into a big bill. The
Providers view and the dashboard show spending against the limit as it
happens. Prices for OpenAI-style services are estimates; correct them in
`swarm/seats.yaml` if you want exact numbers.

## Follow along in Discord

Atrui can post what it is doing to a Discord channel: goals planned, tasks
started and committed, snags, and what runs cost.

1. In Discord, open the channel's settings, then **Integrations**, then
   **Webhooks**. Make a new webhook and copy its URL.
2. Add this line to the `.env` file in your project:

   ```text
   ATRUI_LOG_WEBHOOK_URL=https://discord.com/api/webhooks/...
   ```

3. Start Atrui again. The channel shows `Atrui started` within a few seconds.

Anyone who can read the channel sees your task names and the first line of any
error. Strings that look like keys or passwords are hidden, but use a private
channel. Treat the webhook URL as a password.

## Running it on a server

For a computer that should keep working while you are away, run Atrui as a
background service. See [Running it on a server](docs/ADVANCED.md#running-it-on-a-server)
and the example service file in `deploy/atrui.service`.

## Commands

```text
atrui              open the workspace (and set up the first time)
atrui connect      connect or add an AI service
atrui share        make a link for a teammate
atrui relay        open your dashboard from anywhere, with no port opened
atrui status       a short summary, with how fast Atrui's own socket is answering
atrui project      work on several projects at once
atrui projects     how many projects there are and what each one is for
atrui lessons      what this project has learned from failed tasks
atrui doctor       test your providers and show exactly what each one answers
atrui version      which Atrui is this?
atrui update       install the newest Atrui
atrui uninstall    remove Atrui from this computer
atrui help         every command
```

Start it without the full screen (for logs and servers) with
`atrui start --headless`.

## When a goal fails

The workspace shows one short sentence when something goes wrong. To see exactly
what your provider said, run:

```bash
atrui doctor          # tests one connected account
atrui doctor --all    # tests every connected account
```

It first checks that the provider accepts your key (free), then asks one tiny
question the way the planner does (a fraction of a cent) and prints the
provider's own reply, or its own error message.

## Updating and removing

`atrui version` says which Atrui you have: a release number, or, for a build made
from source, the commit it was built from. `atrui update --check` then says
whether something newer exists (a newer release, or newer code on `main` when
there is no release yet). To be sure you are current, run both:

```bash
atrui version
atrui update --check
```

`atrui update` installs the newest version. It replaces the program in one
step, so an interrupted update never leaves a half-written file behind, and it
says plainly what it did. When no release has been published yet it builds the
newest code from `main` instead, which needs Go.

Atrui also checks for a newer version quietly in the background, at most once a
day. When one exists the workspace shows a single line in its footer:
`Update available (v0.2.0) · run /update`. Nothing pops up and nothing is
installed without you asking. Add `--no-auto-update` to any command (or set
`ATRUI_NO_AUTO_UPDATE=1`) to turn the check off.

`atrui uninstall` removes the program after asking you to type `yes`. Add
`--purge` to remove Atrui's own settings, logs and spending ledger in
`~/.atrui` as well. Neither form touches your git repositories, their commits,
or your AI accounts.

## If something goes wrong

- **"is not a git repository"**: run `git init`, make a first commit, and
  start again.
- **"I could not find @file"**: the file name in your goal does not exist in
  the project. Check the spelling.
- **"Planning needs a pay-per-use provider"**: connect an API key with
  `atrui connect`.
- **A task keeps failing**: after three tries Atrui stops and asks you. Open
  the feed, press `ctrl+d` to see why, and describe the goal more precisely.

## More

- [Atrui in depth](docs/ADVANCED.md): config files, budgets, the stage branch
  and the commands agents use.
- Built for every platform with `CGO_ENABLED=0`: Linux, macOS and Windows.
- MIT licensed. See [LICENSE](LICENSE).

---

[Star this on GitHub](https://github.com/koryei/atrui) · Made by Aarav Banshiwala
/ Koryei · [koryei.tech](https://koryei.tech) · [aarav.wtf](https://aarav.wtf)
