// The pages the relay itself shows. They use no outside files, so they load
// even when nothing else does.

export const ROBOTS = "User-agent: *\nDisallow: /\n";

export const HOME = `<!doctype html>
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
  #problem { min-height: 1.6em; margin: 0 0 8px; color: #EF4444; font-size: 14px; }
</style>
</head>
<body>
<main>
  <h1>Open an Atrui dashboard.</h1>
  <p>Someone shared their Atrui with you? Paste the invite link they sent.</p>
  <form id="open" autocomplete="off">
    <input id="link" type="text" inputmode="url" placeholder="Paste your invite link" aria-label="Invite link" aria-describedby="problem" spellcheck="false">
    <button type="submit">Open</button>
  </form>
  <p id="problem" role="status"></p>

  <h2>Want to share your own?</h2>
  <p>Run this on the computer that runs Atrui. It prints the address of your dashboard, and <code style="display:inline;padding:2px 6px;margin:0">atrui share</code> makes the invite links.</p>
  <code>atrui relay</code>
  <p><a href="https://atrui.tech">What is Atrui?</a></p>
  <small>A relay can see the traffic that passes through it. Only use one you run or trust.</small>
</main>
<script>
  // A link only counts if it names a room on this relay: /r/<24 letters and digits>/...
  // Everything after the room (the page, the ?invite=... part) is kept as it was.
  var form = document.getElementById("open");
  var problem = document.getElementById("problem");
  form.addEventListener("submit", function (e) {
    e.preventDefault();
    var text = document.getElementById("link").value.trim();
    var found = text.match(/\\/r\\/([0-9a-f]{24})(\\/[^?#\\s]*)?([?#]\\S*)?/);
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
`;
