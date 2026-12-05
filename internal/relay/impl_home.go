package relay

import (
	"io"
	"net/http"
	"strings"
)

// homePage is what a visitor sees at the relay's own address: the Atrui header,
// a box for a six-digit code (or a pasted link), and how to share your own
// dashboard. It is a copy of HOME in relay-worker/src/home.js, which is where it
// is edited; a test fails if the two differ. "{{origin}}" is filled in when the
// page is sent.
const homePage = `<!doctype html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>Open an Atrui dashboard</title>
<meta name="description" content="Open an Atrui dashboard from any browser with a six-digit code. Atrui is an unlimited autonomous AI engineering factory in one open-source Go binary.">
<meta name="robots" content="noindex, nofollow">
<meta name="color-scheme" content="dark">
<meta name="theme-color" content="#09090B">
<meta property="og:type" content="website">
<meta property="og:site_name" content="Atrui">
<meta property="og:title" content="Open an Atrui dashboard">
<meta property="og:description" content="Type a six-digit code to open a shared Atrui dashboard from any browser.">
<meta property="og:url" content="{{origin}}/">
<meta property="og:image" content="{{origin}}/assets/og-image.png">
<meta property="og:image:width" content="1200">
<meta property="og:image:height" content="630">
<meta name="twitter:card" content="summary_large_image">
<link rel="icon" href="/assets/favicon.svg" type="image/svg+xml">
<link rel="icon" href="/assets/favicon-32.png" type="image/png" sizes="32x32">
<link rel="apple-touch-icon" href="/assets/apple-touch-icon.png">
<link rel="manifest" href="/site.webmanifest">
<link rel="preload" href="/fonts/inter-latin.woff2" as="font" type="font/woff2" crossorigin>
<link rel="preload" href="/fonts/jetbrains-mono-latin.woff2" as="font" type="font/woff2" crossorigin>
<style>
  @font-face { font-family: "Inter"; src: url("/fonts/inter-latin.woff2") format("woff2");
    font-weight: 100 900; font-style: normal; font-display: swap; }
  @font-face { font-family: "JetBrains Mono"; src: url("/fonts/jetbrains-mono-latin.woff2") format("woff2");
    font-weight: 100 800; font-style: normal; font-display: swap; }
  :root {
    color-scheme: dark;
    --bg: #09090B; --panel: #111114; --line: #222228; --text: #ECECEF;
    --muted: #9B9BA6; --dim: #858590; --amber: #F59E0B; --crimson: #EF4444;
    --sans: "Inter", ui-sans-serif, system-ui, -apple-system, "Segoe UI", Roboto, sans-serif;
    --mono: "JetBrains Mono", ui-monospace, "SF Mono", Menlo, Consolas, monospace;
    --ease: cubic-bezier(0.2, 0.7, 0.2, 1);
  }
  * { box-sizing: border-box; }
  body { margin: 0; min-height: 100dvh; display: flex; flex-direction: column;
    background: var(--bg); color: var(--text); font: 16px/1.6 var(--sans);
    font-variant-numeric: tabular-nums; -webkit-text-size-adjust: 100%; }
  header { display: flex; align-items: center; justify-content: space-between; gap: 16px;
    height: 56px; padding: 0 clamp(16px, 2.2vw, 32px); border-bottom: 1px solid var(--line); }
  .brand { display: inline-flex; align-items: center; gap: 10px; min-height: 44px; color: var(--text); border: 0; }
  .mark { width: 24px; height: 24px; transition: transform 0.4s var(--ease); }
  .brand:hover .mark { transform: rotate(-6deg); }
  .wordmark { font-size: 17px; font-weight: 700; letter-spacing: -0.02em; }
  main { flex: 1; display: grid; grid-template-columns: minmax(0, 1fr); align-content: center; width: 100%; max-width: 480px;
    margin: 0 auto; padding: 40px 24px 56px; }
  h1 { margin: 0 0 12px; font-size: 32px; font-weight: 500; line-height: 1.15; letter-spacing: -0.04em; }
  h2 { margin: 0 0 8px; font-size: 16px; font-weight: 500; }
  p { margin: 0 0 16px; color: var(--muted); }
  .lead { margin-bottom: 24px; }
  form { display: flex; gap: 8px; margin: 0; }
  input { flex: 1 1 0; width: 0; min-width: 0; min-height: 56px; padding: 0 16px; border: 1px solid var(--line);
    border-radius: 12px; background: var(--panel); color: var(--text); font: inherit;
    transition: border-color 0.2s var(--ease); }
  input::placeholder { color: #4A4A53; }
  input:hover { border-color: #2E2E36; }
  input:focus-visible, button:focus-visible, summary:focus-visible, a:focus-visible {
    outline: 2px solid var(--amber); outline-offset: 2px; }
  #code { text-align: center; padding-left: calc(16px + 0.3em); letter-spacing: 0.3em;
    font: 500 28px/1 var(--mono); font-variant-numeric: tabular-nums; }
  #code::placeholder { letter-spacing: 0.3em; }
  button { min-height: 56px; padding: 0 22px; border: 0; border-radius: 12px; background: var(--amber);
    color: var(--bg); font: inherit; font-weight: 600; cursor: pointer;
    transition: opacity 0.2s var(--ease), transform 0.2s var(--ease); }
  button:hover { opacity: 0.88; }
  button:active { transform: translateY(1px); }
  #problem { min-height: 1.6em; margin: 12px 0 0; color: var(--crimson); font-size: 14px; }
  details { margin: 8px 0 40px; }
  summary { display: flex; align-items: center; min-height: 44px; width: fit-content; cursor: pointer;
    color: var(--muted); font-size: 14px; border-radius: 6px; transition: color 0.2s var(--ease); }
  summary:hover { color: var(--text); }
  details form { margin-top: 4px; }
  details input, details button { min-height: 48px; font-size: 15px; }
  section { padding-top: 32px; border-top: 1px solid var(--line); }
  code { display: block; margin: 0 0 8px; padding: 12px 16px; border: 1px solid var(--line); border-radius: 10px;
    background: var(--panel); color: var(--text); font: 14px/1.5 var(--mono); }
  code::before { content: "$ "; color: var(--amber); }
  a { color: var(--amber); text-decoration: none; border-bottom: 1px solid var(--line);
    transition: border-color 0.2s var(--ease); }
  a:hover { border-bottom-color: var(--amber); }
  header a.quiet { display: inline-flex; align-items: center; min-height: 44px; color: var(--muted); font-size: 14px; border: 0; }
  header a.quiet:hover { color: var(--text); }
  small { display: block; margin-top: 24px; color: var(--dim); font-size: 12px; line-height: 1.5; }
  @media (max-width: 420px) {
    h1 { font-size: 28px; }
    #code { font-size: 24px; }
    button { padding: 0 18px; }
  }
  @media (prefers-reduced-motion: reduce) {
    * { transition: none !important; }
  }
</style>
</head>
<body>
<svg width="0" height="0" style="position:absolute" aria-hidden="true">
  <symbol id="i-mark" viewBox="0 0 32 32">
    <path d="M11 16h5M16 7v18M16 7h6M16 16h6M16 25h6" fill="none" stroke="#858590" stroke-width="1.9" stroke-linecap="round"/>
    <circle cx="7.5" cy="16" r="4" fill="#F59E0B"/>
    <circle cx="25" cy="7" r="2.8" fill="#ECECEF"/><circle cx="25" cy="16" r="2.8" fill="#ECECEF"/><circle cx="25" cy="25" r="2.8" fill="#ECECEF"/>
  </symbol>
</svg>
<header>
  <a class="brand" href="https://atrui.tech" aria-label="Atrui home">
    <svg class="mark" aria-hidden="true"><use href="#i-mark"/></svg>
    <span class="wordmark">Atrui</span>
  </a>
  <a class="quiet" href="https://atrui.tech">What is Atrui?</a>
</header>
<main>
  <h1>Open an Atrui dashboard.</h1>
  <p class="lead">Type the six-digit code that came with the invite.</p>
  <form id="code-form" autocomplete="off">
    <input id="code" type="text" inputmode="numeric" autocomplete="one-time-code" maxlength="7"
      placeholder="000 000" aria-label="Six-digit code" aria-describedby="problem" spellcheck="false" autofocus>
    <button type="submit">Open</button>
  </form>
  <p id="problem" role="status"></p>

  <details>
    <summary>Have a link instead?</summary>
    <form id="link-form" autocomplete="off">
      <input id="link" type="text" inputmode="url" placeholder="Paste your invite link" aria-label="Invite link" spellcheck="false">
      <button type="submit">Open</button>
    </form>
  </details>

  <section>
    <h2>Want to share your own?</h2>
    <p>Run these on the computer that runs Atrui. The second one prints a six-digit code that works once, for ten minutes.</p>
    <code>atrui relay</code>
    <code>atrui share --code</code>
    <small>A relay can see the traffic that passes through it. Only use one you run or trust.</small>
  </section>
</main>
<script>
  var problem = document.getElementById("problem");
  var codeBox = document.getElementById("code");

  // Show the code as "123 456" while it is typed, and open it as soon as the
  // sixth digit is in.
  codeBox.addEventListener("input", function () {
    var digits = codeBox.value.replace(/\D/g, "").slice(0, 6);
    codeBox.value = digits.length > 3 ? digits.slice(0, 3) + " " + digits.slice(3) : digits;
    if (digits.length === 6) redeem(digits);
  });
  document.getElementById("code-form").addEventListener("submit", function (e) {
    e.preventDefault();
    var digits = codeBox.value.replace(/\D/g, "");
    if (digits.length === 6) redeem(digits);
    else problem.textContent = "A code has six digits.";
  });

  var busy = false;
  function redeem(digits) {
    if (busy) return;
    busy = true;
    problem.textContent = "";
    fetch("/pair/redeem", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ code: digits })
    }).then(function (res) {
      if (res.ok) return res.json().then(function (body) { window.location.assign(body.url); });
      problem.textContent = res.status === 429
        ? "Too many wrong codes. Wait a minute, then try again."
        : "That code did not work. A code works once and lasts ten minutes. Ask for a new one.";
    }).catch(function () {
      problem.textContent = "Could not reach the relay. Check your connection and try again.";
    }).then(function () { busy = false; });
  }

  // A link only counts if it names a room on this relay: /r/<24 letters and digits>/...
  // Everything after the room (the page, the ?token=... part) is kept as it was.
  document.getElementById("link-form").addEventListener("submit", function (e) {
    e.preventDefault();
    var text = document.getElementById("link").value.trim();
    var found = text.match(/\/r\/([0-9a-f]{24})(\/[^?#\s]*)?([?#]\S*)?/);
    if (!found) {
      problem.textContent = "That does not look like an Atrui invite link. It contains /r/ followed by a long code.";
      return;
    }
    problem.textContent = "";
    window.location.assign("/r/" + found[1] + (found[2] || "/") + (found[3] || ""));
  });
</script>
</body>
</html>
`

// robotsTxt keeps search engines away from every page on a relay: they are
// private dashboards, not content.
const robotsTxt = "User-agent: *\nDisallow: /\n"

func (s *server) handleRobots(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	io.WriteString(w, robotsTxt)
}

func (s *server) serveHome(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "public, max-age=300")
	io.WriteString(w, strings.ReplaceAll(homePage, "{{origin}}", s.origin(r)))
}
