package relay

import (
	"io"
	"net/http"
)

// homePage is what a visitor sees at the relay's own address. It explains what
// the address is for and where to get Atrui. It uses no outside files, so it
// loads even when nothing else does.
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
  p { margin: 0 0 16px; color: #9B9BA6; }
  code { display: block; margin: 0 0 16px; padding: 12px 14px; border: 1px solid #222228;
    border-radius: 10px; background: #111114; color: #ECECEF;
    font: 14px/1.5 "JetBrains Mono", ui-monospace, SFMono-Regular, Menlo, monospace; }
  a { color: #F59E0B; text-decoration: none; border-bottom: 1px solid #222228; }
  a:hover { border-bottom-color: #F59E0B; }
  small { color: #858590; font-size: 13px; }
</style>
</head>
<body>
<main>
  <h1>This is an Atrui relay.</h1>
  <p>A relay lets you open your own Atrui dashboard from a phone or another computer, without opening a port on your network. Nobody gets in without an invite link.</p>
  <p>To use it, run this on the computer that runs Atrui:</p>
  <code>atrui relay</code>
  <p>It prints the address of your dashboard.</p>
  <p><a href="https://atrui.tech">What is Atrui?</a></p>
  <small>A relay can see the traffic that passes through it. Only use one you run or trust.</small>
</main>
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
