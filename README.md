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
go install github.com/koryei/atrui/cmd/atrui@latest
```

This needs [Go](https://go.dev/dl/) (version 1.26 or newer) and
[git](https://git-scm.com/). Atrui is one program with nothing else to install.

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

**Swarm** is the theater: one card for every worker that is running, in every
project, showing its job, the model it uses, how long it has worked, what it
has spent, and how many lines it added and removed. Under the cards you can read
the workers talking: the orchestrator handing out a task, a worker asking for
another part's interface, a hand-off to the tester and the tester's verdict.
Press `p` to look at one project at a time, or all of them.

![The Swarm view: three worker cards and the messages between the workers](docs/images/terminal-swarm.png)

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

## The web dashboard

While Atrui runs, open <http://localhost:3000>. It shows the same four views
as the terminal, and you can type goals into it from your phone or another
computer.

![The web dashboard's workspace: goals and tasks, a live feed and a prompt box](docs/images/web-workspace.png)

For every finished task there is a **See changes** button that shows exactly
what changed.

![The change viewer showing what one task added and removed](docs/images/web-changes.png)

The **Swarm** tab updates live, without waiting for a refresh. Click a worker to
open a side panel with the files it is writing and the test output, as it
happens.

![The web Swarm tab with worker cards and the agent-to-agent feed](docs/images/web-swarm.png)
![A worker's live edits and test output in the side panel](docs/images/web-swarm-drawer.png)

The **Providers** and **Projects** views match the terminal, and the page
works on a phone. Raw technical text stays behind a **Details** button.

![The web Providers view with a spending bar and a card for each service](docs/images/web-providers.png)
![The web Projects view with share links](docs/images/web-projects.png)

<img src="docs/images/web-mobile.png" alt="The dashboard on a phone" width="300">

![A task's technical details, opened from the feed](docs/images/web-details.png)

### Share it with someone

```bash
atrui share                       # a look-only link
atrui share --collaborator        # they can also add goals
atrui share --list                # see who has a link
atrui share --revoke <id>         # stop a link working
```

You can also make a link from the Projects view (`s` for look-only, `a` for a
collaborator). Links expire after a week unless you choose otherwise. Opening
the dashboard on the same computer needs no link. From any other computer,
anyone without a link is refused, and anyone with one can see your project, so
send it only to people you trust.

## Connecting more services

Run `atrui connect` at any time, or press `+` in the Providers view. You can
connect:

- **AgentRun Cloud**: one or more API keys, pay per run.
- **OpenAI**: a ChatGPT plan through Codex, or an API key.
- **Anthropic**: a Claude plan through Claude Code, or an API key.
- **Any OpenAI-compatible service**: OpenRouter, DeepSeek, a local Ollama, and
  so on.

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

## Running it on a server

For a computer that should keep working while you are away, run Atrui as a
background service. See [Running it on a server](docs/ADVANCED.md#running-it-on-a-server)
and the example service file in `deploy/atrui.service`.

## Commands

```text
atrui              open the workspace (and set up the first time)
atrui connect      connect or add an AI service
atrui share        make a link for a teammate
atrui status       a short summary, without the full screen
atrui project      work on several projects at once
atrui help         every command
```

Start it without the full screen (for logs and servers) with
`atrui start --headless`.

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
