# Putting Atrui online

Two things are online, and they are separate. Both run on Cloudflare's **free**
plan, on the domain `atrui.tech`, which is already managed by Cloudflare.

| What | Address | What it is | Where it lives in this repository |
| --- | --- | --- | --- |
| The landing page | `https://atrui.tech` (and `www`) | The public page that explains Atrui. Plain files, nothing to run. | `site/`, published by `wrangler.jsonc` |
| The relay | `https://app.atrui.tech` | Lets you, or anyone you invite, open an Atrui dashboard from a phone or another computer. | `relay-worker/` |

You need a free Cloudflare account that owns the `atrui.tech` domain, and Node.js
(any recent version) on the computer you deploy from. Nothing else is installed
permanently: every command below runs Cloudflare's tool, `wrangler`, through `npx`.

---

## Sign in once

```bash
npx wrangler login
```

This opens your browser. Approve the request and you are signed in.

---

## Part 1: the landing page

From the project folder:

```bash
npx wrangler deploy
```

That is the whole step. `wrangler.jsonc` says which folder to publish (`site/`)
and attaches `atrui.tech` and `www.atrui.tech` to it. Cloudflare creates the DNS
records and the certificate for you.

Publish it again after any change to `site/` by running the same command.

Check it:

```bash
curl -sI https://atrui.tech/ | head -1          # HTTP/2 200
curl -s -o /dev/null -w "%{http_code}\n" https://atrui.tech/nope   # 404, shows the 404 page
```

`site/.assetsignore` keeps the Go test file in that folder off the public site.

### Get found on Google

1. Open <https://search.google.com/search-console> and add the property
   `atrui.tech` (the "Domain" type). Because Cloudflare runs your DNS, Google can
   add its verification record automatically if you sign in with the same
   Cloudflare account.
2. Under **Sitemaps**, submit `sitemap.xml`.
3. Share the page once on a social network and check the preview card. The share
   image is `site/assets/og-image.png` (1200 x 630); its source is
   `docs/brand/og-image.html`.

---

## Part 2: the relay on `app.atrui.tech`

The relay is a small program that sits between a visitor and your computer.
Your computer calls out to it and keeps the line open (`atrui relay`), so you
never open a port on your network. When someone opens your dashboard address,
the relay passes their request down the line and brings your computer's answer
back.

Here it runs as a **Cloudflare Worker with Durable Objects** (`relay-worker/`):
no server to keep running, and a room sleeps while nobody is using it, which is
why it fits in the free plan. It speaks exactly the same messages as the Go relay
(`atrui serve-relay`), so the tunnel on your computer is the same either way.

### Branding

`app.atrui.tech` looks like the landing page: the Atrui mark and wordmark, Inter
and JetBrains Mono, the same icons, web manifest and share image. The files come
from `site/` (the single source) and are copied to two places, because each relay
has to serve them itself:

- `relay-worker/public/` for the Cloudflare Worker;
- `internal/relay/static/` for the Go relay (`atrui serve-relay`), built into the
  program.

If you change a logo, icon or font in `site/`, copy it to both places. A test
(`go test ./internal/relay`) fails until you do. The home page text itself is in
`relay-worker/src/home.js`; `internal/relay/impl_home.go` holds an identical copy,
and the same test checks that too.

### What it does and does not protect

- Opening a dashboard from another computer needs an **invite link** made with
  `atrui share`, or the dashboard's own **passcode** (both below). The relay only
  passes traffic; the dashboard itself checks who is asking.
- The registration key decides **who may open a room** on your relay, which keeps
  strangers from using your free allowance. It does not control who may *visit* a
  dashboard.
- The relay can see the traffic that passes through it (it is not end to end
  encrypted). Only share dashboards through a relay you run or trust.
- Addresses look like `https://app.atrui.tech/r/<long code>/`. Separate
  subdomains per room (`--subdomains`) are only available on the Go relay.

### Who can get in

There are three ways into a dashboard, and they do not give the same powers:

| Way in | What it is | What you may do |
| --- | --- | --- |
| This computer | `http://localhost:28784/` on the machine running Atrui | Everything: you are the owner |
| An invite link | Made with `atrui share` (or handed out by the relay's pairing code) | A `viewer` invite may look; a `collaborator` invite may also add goals |
| The passcode | Six digits typed on the sign-in screen | Everything: the passcode signs you in as the owner |

An invite does not need the passcode, and the passcode does not need an invite.
Use invites for other people, and the passcode for yourself when you reach the
dashboard through a tunnel or a forwarded port.

### The passcode

The dashboard is guarded by a six-digit passcode:

```bash
atrui passcode          # show the code and the address to open
atrui passcode new      # make a new code
atrui passcode off      # turn the gate off (only on a machine you trust)
atrui passcode on       # turn it back on with a fresh code
```

The code is kept in `.atrui/passcode`, readable only by you. A sign-in lasts
30 days; `atrui passcode new` changes the code but does not sign anyone out,
because sessions are signed with a separate key (`.atrui/session.key`).

Six digits is only a million combinations, so the dashboard limits guesses:
five wrong codes from one address lock it for a minute, every further wrong code
doubles that up to an hour, and a right code clears the count. Without that
limit a script would walk the whole space in minutes. The address is taken from
the connection itself, never from a forwarding header, so a guesser cannot claim
a fresh identity for every try.

This is not the same as the relay's six-digit pairing code above: that one is
used once, lasts ten minutes, and only hands out an invite link. The dashboard
passcode is the long-lived code for the dashboard itself.

### Public addresses need TLS

The passcode and the invite token travel inside each request, and plain HTTP
does not hide them from anyone on the path. Any address that is not `localhost`
must be behind HTTPS: Cloudflare does this for `app.atrui.tech`, and a reverse
proxy (Caddy, nginx) does it on your own server. Do not forward a port to the
dashboard over plain HTTP and call it remote access.

### Deploy it

```bash
cd relay-worker
npx wrangler deploy
npx wrangler secret put RELAY_KEY      # type the registration key when asked
```

Make the key a long random string and keep a copy: every computer that opens a
room needs it.

```bash
openssl rand -hex 24
```

### Check it

```bash
curl -s https://app.atrui.tech/healthz                        # ok
curl -sI https://app.atrui.tech/ | grep -i x-robots-tag       # noindex, nofollow
```

Then prove the whole thing works, using the real tunnel from the Go code (this
test opens a room, sends requests through it, makes a six-digit code and uses it,
and checks the answers):

```bash
ATRUI_TEST_WORKER_URL=https://app.atrui.tech \
ATRUI_TEST_WORKER_KEY="your key" \
go test ./internal/relay -run Worker -v
```

### Use it from your computer

```bash
atrui                                         # start Atrui as usual
ATRUI_RELAY_KEY="your key" atrui relay        # in a second window
atrui share --collaborator                    # prints the link to use from your phone
atrui passcode                               # the code, in case you open the dashboard itself
```

Open the link on your phone using mobile data, not your home wifi, to prove it
works from outside.

### Someone you invited

Make them a six-digit code on the computer that owns the dashboard:

```bash
atrui share --code                  # look only
atrui share --code --collaborator   # they can add goals too
```

They open <https://app.atrui.tech>, type the six digits, and are in. The code works
once and lasts ten minutes. If they only have a long link instead, the box under
"Have a link instead?" takes that. Your computer has to be on and running
`atrui relay` for it to work.

Six digits are easy to guess in theory, so the relay limits guessing: five wrong
codes per visitor in ten minutes, thirty a minute across everyone, and a code is
gone after one use. Send a code only to the person it is for.

### Free-plan limits

Cloudflare's free plan allows 100,000 Worker requests and 100,000 Durable Object
requests per day. A dashboard that is open and refreshing uses a few requests per
second, so the allowance covers a handful of people comfortably. If you ever
exceed it, Cloudflare pauses the relay until the next day instead of charging
you. A live stream (the Swarm view) keeps one room awake while it is open.

---

## Part 3: publishing a release

`install.sh` and `atrui update` only install a build that a release lists in its
`SHA256SUMS` file with a matching checksum. That way a swapped or damaged
download is refused instead of run. Before the first release exists, both fall
back to building the newest code with Go, which Go itself checks against its
public checksum database.

To publish, push a version tag from `main`:

```bash
git tag v0.1.0
git push origin v0.1.0
```

The `release` workflow (`.github/workflows/release.yml`) runs the tests, builds
Atrui for Linux and macOS (Intel and ARM) and Windows, names each file
`atrui_<os>_<arch>`, writes `SHA256SUMS`, and attaches all of it to a new GitHub
release. After it finishes, check from a clean computer:

```bash
curl -fsSL https://atrui.tech/install.sh | sh
atrui update --check
```

Never upload a build by hand without also updating `SHA256SUMS`: the installer
and updater will refuse it.

---

## What has and has not been tested

- The landing page, its metadata, the share image and the icons: checked in a
  real browser and by the tests in `site/site_test.go`. It is live on
  `atrui.tech` and `www.atrui.tech`.
- The relay Worker: run locally and on the live address with the real tunnel,
  covering a plain request, a POST, a 200 KB answer, a live stream that arrives
  before it ends, redirects and cookies kept inside the room, an unconnected room,
  and a computer without the key being refused.
- Not tested: a person actually opening a shared dashboard from a phone, more
  than one computer at once, and the free-plan limits under real traffic.

## If something goes wrong

- **A change to `site/` does not show up:** run `npx wrangler deploy` again from
  the project folder, then reload with a hard refresh.
- **`wrangler deploy` says the domain already has a record:** open the Cloudflare
  dashboard, DNS, and delete the old `A` / `CNAME` record for that name. Then
  deploy again.
- **The tunnel says the relay refused the connection (403):** the key is missing
  or wrong. Set `ATRUI_RELAY_KEY` to the same value you gave `wrangler secret put`.
- **A visitor sees "That Atrui is not connected right now":** start `atrui`, then
  `atrui relay`, on the computer that owns the dashboard.
- **You want to run the relay yourself on a server:** the `Dockerfile` builds the
  Go relay, and `Procfile`, `heroku.yml` and `fly.toml` are ready-made settings for
  Heroku and Fly.io. Set `ATRUI_RELAY_PUBLIC_URL` to the address people will use.
