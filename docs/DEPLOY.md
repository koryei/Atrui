# Putting Atrui online

Two things go online, and they are separate:

| What | Address | What it is | Where it runs |
| --- | --- | --- | --- |
| The landing page | `https://atrui.tech` | The public page that explains Atrui (the `site/` folder). It is plain files, nothing to run. | GitHub Pages (free) |
| The relay | `https://app.atrui.tech` | A small server that lets you open your own Atrui dashboard from a phone or another computer. | Fly.io (a few dollars a month) |

You do the landing page first. It takes about 15 minutes plus waiting for DNS.

You need: the GitHub account that owns the repository, and a login to wherever
you bought `atrui.tech` (called the "registrar" below, for example Namecheap or
Cloudflare).

---

## Part 1: the landing page on `atrui.tech`

### 1. Turn on GitHub Pages

1. Open the repository on GitHub: **Settings > Pages**.
2. Under **Build and deployment > Source**, choose **GitHub Actions**.
3. Open **Settings > Secrets and variables > Actions > Variables** and press
   **New repository variable**. Name: `DEPLOY_PAGES`. Value: `true`.
   (This is the switch. Until it exists, the publish job is skipped on purpose.)
4. Open the **Actions** tab, choose **Landing page** on the left, press **Run
   workflow**. Wait for the green tick (about a minute).

The page is now live at `https://koryei.github.io/Atrui/`. The address works,
but the page looks for its files at the top of a domain, so use the real domain
in the next steps before you judge how it looks.

From now on, every change that reaches `main` under `site/` is published
automatically.

### 2. Point your domain at it

At your registrar, open the DNS settings for `atrui.tech` and add these records.
Delete any old `A`, `AAAA` or `CNAME` record for `@` or `www` first.

| Type | Name | Value |
| --- | --- | --- |
| A | `@` | `185.199.108.153` |
| A | `@` | `185.199.109.153` |
| A | `@` | `185.199.110.153` |
| A | `@` | `185.199.111.153` |
| AAAA | `@` | `2606:50c0:8000::153` |
| AAAA | `@` | `2606:50c0:8001::153` |
| AAAA | `@` | `2606:50c0:8002::153` |
| AAAA | `@` | `2606:50c0:8003::153` |
| CNAME | `www` | `koryei.github.io` |

(These are GitHub's published Pages addresses. If you want to double-check
them, they are listed in GitHub's "Managing a custom domain for your GitHub
Pages site" page.)

If your registrar is Cloudflare, set each record to **DNS only** (grey cloud)
until GitHub has issued the certificate.

### 3. Tell GitHub the domain

1. **Settings > Pages > Custom domain**: type `atrui.tech` and press **Save**.
2. Wait until GitHub shows a green "DNS check successful" (a few minutes, up to
   a day in rare cases).
3. Tick **Enforce HTTPS**.
4. Recommended: in your GitHub profile, **Settings > Pages > Add a domain** and
   verify `atrui.tech`, so nobody else can ever publish a page on it.

### 4. Check it

```bash
curl -sI https://atrui.tech | head -3                     # HTTP/2 200
curl -s  https://atrui.tech/robots.txt                    # mentions the sitemap
curl -sI https://atrui.tech/assets/og-image.png | head -3 # 200, content-type image/png
```

Then look at how a shared link will appear:

- Facebook / WhatsApp / Instagram: <https://developers.facebook.com/tools/debug/>
- LinkedIn: <https://www.linkedin.com/post-inspector/>
- Structured data: <https://search.google.com/test/rich-results>

Paste `https://atrui.tech`. If a tool shows an old picture, use its "scrape
again" button; these tools remember pictures for days.

### 5. Get found on Google

1. Open <https://search.google.com/search-console> and add a **Domain**
   property for `atrui.tech`. It asks for one DNS `TXT` record: add it at your
   registrar.
2. Under **Sitemaps**, submit `https://atrui.tech/sitemap.xml`.
3. In your GitHub repository, press the gear next to **About** and set the
   website to `https://atrui.tech`, and add topics such as `ai-agents`,
   `golang`, `developer-tools`, `autonomous-agents`. This helps both people and
   search engines connect the two.

New sites take days to weeks to show up in search. Nothing you do here speeds
that up much; the page itself is already set up correctly.

---

## Part 2: the relay on `app.atrui.tech`

The relay is the small server behind **Remote access** on the landing page. You
only need it if you want to open your dashboard away from home. Do this after the
landing page is up.

Before you start, one decision:

- **Private relay (recommended for now).** You set a registration key. Only
  computers that know the key can open a room. Strangers cannot use your server.
- **Open relay.** No key: anyone can run `atrui relay` and your server carries
  their dashboard traffic. A relay can see everything that passes through it
  (it is not end-to-end encrypted), so running one for strangers is a promise
  you should only make deliberately.

### 1. Install Fly.io's tool and sign in

```bash
brew install flyctl        # or see https://fly.io/docs/flyctl/install/
fly auth login
```

### 2. Create the app and set the key

Run these in the repository folder (it holds `fly.toml` and the `Dockerfile`).

```bash
fly apps create atrui-relay          # if the name is taken, pick another and
                                     # change `app` in fly.toml to match
fly secrets set ATRUI_RELAY_KEY="$(openssl rand -hex 24)" --app atrui-relay
```

That prints nothing you need to keep; read the key back later from your own
computer's notes, or set it from a value you choose yourself:

```bash
fly secrets set ATRUI_RELAY_KEY="a-long-random-phrase-only-you-know" --app atrui-relay
```

Keep that phrase somewhere safe (a password manager). You need it on your own
computer in step 5. Skip the `secrets` line to run an open relay.

### 3. Deploy

```bash
fly deploy
```

`fly.toml` already keeps one machine running all the time (the relay holds
connections open, so it must never be put to sleep).

### 4. Give it your address

```bash
fly certs add app.atrui.tech --app atrui-relay
fly certs show app.atrui.tech --app atrui-relay
```

The second command prints the DNS record Fly wants. At your registrar add:

| Type | Name | Value |
| --- | --- | --- |
| CNAME | `app` | `atrui-relay.fly.dev` |

(If Fly's output asks for different values, follow Fly's output.) Run `fly certs
show` again until it says the certificate is issued.

### 5. Check it

```bash
curl -s https://app.atrui.tech/healthz                        # ok
curl -sI https://app.atrui.tech/ | grep -i x-robots-tag       # noindex, nofollow
```

Open <https://app.atrui.tech> in a browser: you should see "This is an Atrui
relay." Then, on the computer that runs Atrui:

```bash
atrui                                         # start Atrui as usual
ATRUI_RELAY_KEY="your phrase" atrui relay     # in a second window
atrui share --collaborator                    # prints the link to use from your phone
```

Open the link from your phone on mobile data (not your home wifi) to prove it
works from outside.

---

## What has and has not been tested

- The landing page, its metadata, the share image and the icons: checked in a
  real browser and by the tests in `site/site_test.go`.
- The relay's Docker image: built and run on a laptop; its front page and
  `/healthz` answered.
- Not tested here: the GitHub Pages workflow itself (it runs on GitHub), the
  Fly.io deployment, DNS and certificates, and the relay under a real internet
  connection. Expect to read an error message or two on the first attempt.

## If something goes wrong

- **The domain shows a GitHub "404" page:** the workflow has not run yet, or
  `DEPLOY_PAGES` is not set. Run the **Landing page** workflow by hand.
- **"DNS check unsuccessful" in Pages:** a leftover old record at your registrar
  is the usual cause. Remove it and wait ten minutes.
- **`fly deploy` fails on the app name:** change `app` in `fly.toml`.
- **The relay says "Atrui is not running here":** start `atrui` before
  `atrui relay`.
- **Running your own relay somewhere else:** the `Dockerfile` works on any host
  that runs containers, and `Procfile` runs it on Heroku. Set
  `ATRUI_RELAY_PUBLIC_URL` to the address people will use.
