package relay

import (
	"io"
	"net/http"
)

// homePage is what a visitor sees at the relay's own address: a box for a
// six-digit code (or a pasted link), and how to share your own dashboard. It is
// the same page the Cloudflare Worker version shows (relay-worker/src/home.js).
// It uses no outside files, so it loads even when nothing else does.
const homePage = `<!doctype html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<meta name="robots" content="noindex, nofollow">
<meta name="color-scheme" content="dark">
<meta name="theme-color" content="#09090B">
<title>Atrui relay</title>
<style>
  :root { color-scheme: dark; }
  * { box-sizing: border-box; }
  body { margin: 0; min-height: 100dvh; display: grid; place-items: center; padding: 24px;
    background: #09090B; color: #ECECEF;
    font: 16px/1.6 Inter, ui-sans-serif, system-ui, -apple-system, "Segoe UI", sans-serif; }
  main { width: 100%; max-width: 520px; }
  h1 { margin: 0 0 12px; font-size: 28px; font-weight: 500; letter-spacing: -0.02em; }
  h2 { margin: 32px 0 8px; font-size: 16px; font-weight: 500; }
  p { margin: 0 0 16px; color: #9B9BA6; }
  code { display: block; margin: 0 0 16px; padding: 12px 14px; border: 1px solid #222228;
    border-radius: 10px; background: #111114; color: #ECECEF;
    font: 14px/1.5 "JetBrains Mono", ui-monospace, SFMono-Regular, Menlo, monospace; }
  form { display: flex; gap: 8px; margin: 0 0 8px; }
  input { flex: 1; min-width: 0; min-height: 44px; padding: 0 14px; border: 1px solid #222228;
    border-radius: 10px; background: #111114; color: #ECECEF; font: inherit; }
  input:focus-visible, button:focus-visible { outline: 2px solid #F59E0B; outline-offset: 2px; }
  button { min-height: 44px; padding: 0 18px; border: 0; border-radius: 10px;
    background: #F59E0B; color: #09090B; font: inherit; font-weight: 500; cursor: pointer; }
  button:hover { background: #FBBF24; }
  a { color: #F59E0B; text-decoration: none; border-bottom: 1px solid #222228; }
  a:hover { border-bottom-color: #F59E0B; }
  small { color: #858590; font-size: 13px; }
  #code { flex: 1; text-align: center; letter-spacing: 0.3em; font: 500 28px/1 "JetBrains Mono", ui-monospace, Menlo, monospace;
    font-variant-numeric: tabular-nums; min-height: 56px; }
  #code::placeholder { color: #4A4A53; }
  details { margin: 8px 0 0; }
  summary { cursor: pointer; color: #9B9BA6; font-size: 14px; min-height: 44px; display: flex; align-items: center; }
  summary:focus-visible { outline: 2px solid #F59E0B; outline-offset: 2px; }
  details form { margin-top: 4px; }
  #problem { min-height: 1.6em; margin: 0 0 8px; color: #EF4444; font-size: 14px; }
</style>
</head>
<body>
<main>
  <h1>Open an Atrui dashboard.</h1>
  <p>Type the six-digit code that came with the invite.</p>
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

  <h2>Want to share your own?</h2>
  <p>Run these on the computer that runs Atrui. The second one prints a six-digit code that works once, for ten minutes.</p>
  <code>atrui relay</code>
  <code>atrui share --code</code>
  <p><a href="https://atrui.tech">What is Atrui?</a></p>
  <small>A relay can see the traffic that passes through it. Only use one you run or trust.</small>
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

func serveHome(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "public, max-age=300")
	io.WriteString(w, homePage)
}
