# Atrui brand kit

One look for the terminal screen, the console on `:28784` and atrui.tech.
Atrui loads this file into every worker's instructions when it is in a
project's root, so anything built for a project follows it. Keep it short.

## Seven principles

1. **Co-architect, never vibe code.** Read this kit, the spec and the package
   contracts first, say the plan in plain words, change only what the task
   allows, and ship nothing the tests do not pass. Use the tokens and parts
   that exist; do not invent new ones.
2. **Sub-millisecond responsiveness.** A live number never moves the layout:
   timers, counters and `$` meters use `tabular-nums`. The screen updates the
   moment an event arrives (the terminal's messages, the console's live
   stream); local data never shows a spinner and no animation runs past
   200ms. Show a latency figure only when it was measured.
3. **Calm green-grey hierarchy.** One dark canvas, one raised surface, 1px
   hairlines, one green accent. Hierarchy comes from size, weight and spacing,
   never from shadows, glows or gradients.
4. **Progressive disclosure.** The default view is the plain-English feed.
   Raw diffs, traces and error text sit behind `Ctrl+D` or a "Details" control,
   never in a primary view.
5. **Single-viewport discipline.** A primary screen fits one viewport (`100dvh`
   on the web, the terminal's own height) with no page scroll on desktop.
   Long lists scroll inside their own panel.
6. **Spatial and multiplayer clarity.** Show where things are and who is
   there: work grouped by project, one pane per agent, people online as
   initials, handoffs listed in words between the two sides.
7. **Deterministic two-tap safety.** Anything destructive or outward-facing
   (rollback, ship to main, delete) takes two deliberate taps. The first tap
   turns the control crimson and says exactly what will happen ("Tap again to
   undo every change of this goal"); it resets by itself after a few seconds.
   Nothing else may lose work in one tap.

## Name and mark

- The name is **Atrui**, with a capital A, in the wordmark, headers, titles and
  sentences. The command you type is the one exception: it is `atrui`, in code
  style, because that is the program's file name.
- `site/` is the one source of the brand files. The relay at `app.atrui.tech` carries
  copies (`relay-worker/public/`, `internal/relay/static/`); a test keeps them equal.
- The mark (`site/assets/logo.svg`, `site/assets/favicon.svg`) is one accent
  orchestrator node branching into three parallel worker nodes. Do not recolour,
  rotate, outline, add a glow or put words inside it.
- Headers: web and site show the mark, then `Atrui` in Inter 700. The terminal
  shows `◈ Atrui`.

## Colour

Dark only. Flat fills and 1px hairlines: no gradients, no glows, no drop
shadows, no pure black or pure white. The ground is a green-tinted charcoal,
close to the reference the owner picked.

**One accent.** Green means active, good or selected. Grey means everything
else - waiting, costs, handoffs, second thoughts. Crimson is only for what a
person must act on: a failure, a stuck task, a destructive control, the second
tap of a safety control. Nothing else gets a colour.

| Token | Hex | Use |
| --- | --- | --- |
| `--ground` | `#252A26` | page base |
| `--side` | `#1F2420` | sidebar, fields, sunk surfaces |
| `--panel` | `#232824` | cards and raised surfaces |
| `--panel-2` | `#272D29` | chips, hovers, one step up |
| `--line` | `#303531` | every border and divider, 1px |
| `--line-soft` | `#2A2F2B` | quieter dividers, empty tracks |
| `--text` | `#ECEFEC` | body text |
| `--muted` | `#A6B0A8` | secondary text, labels |
| `--dim` | `#8A948C` | tertiary text, never below this |
| `--accent` | `#34C46F` | the one accent: selection, focus, live, main button |
| `--accent-bright` | `#6BE39A` | the lit top of a chart |
| `--accent-deep` | `#06A14B` | the saturated dot the reference uses |
| `--accent-soft` | `#173D26` | tinted border of a green pill |
| `--accent-dim` | `#12291B` | tinted fill of a green pill or the active tab |
| `--alert` | `#F4736F` | needs a person, destructive, the second tap |
| `--alert-soft` | `#3B2020` | tinted fill of a crimson pill |
| `--on-accent` | `#0B120D` | words on a filled accent |

Rules:

- State is never colour alone: pair it with a symbol or a word (`✓ passed`,
  `✗ stuck`, `● working`).
- Text on a filled accent is `--on-accent`. Body text meets 4.5:1 on `--panel`
  and `--ground`; `--line` and `--line-soft` are only for borders.
- A pill is an outlined, tinted chip with a mono word: the accent at
  `--accent-dim` with a `--accent-soft` border, or `--alert-soft` with a
  crimson border.

```css
:root {
  --ground: #252A26; --side: #1F2420; --panel: #232824; --panel-2: #272D29;
  --line: #303531; --line-soft: #2A2F2B;
  --text: #ECEFEC; --muted: #A6B0A8; --dim: #8A948C;
  --accent: #34C46F; --accent-bright: #6BE39A; --accent-deep: #06A14B;
  --accent-soft: #173D26; --accent-dim: #12291B;
  --alert: #F4736F; --alert-soft: #3B2020; --on-accent: #0B120D;
  --sans: "Inter", ui-sans-serif, system-ui, sans-serif;
  --mono: "JetBrains Mono", ui-monospace, "SF Mono", Menlo, monospace;
}
```

## Type

- **Inter** for interface text and headlines. **JetBrains Mono** for code, file
  paths, commit ids, commands, timers, money and status pills.
- Every number that changes or lines up uses `font-variant-numeric:
  tabular-nums`.
- Body 15px/1.5. Labels 13px; dense product chrome (tabs, tags, timestamps)
  never goes below 12px. Weights 400, 500, 600, 700 only. No italics for
  emphasis.

## Shape

- Radius: 14px for panels, 10px for inputs and buttons, 8px for chips and
  pills, 999px only for a bar or a dot.
- Panels have a lighter top edge (1px) for depth instead of a shadow.
- Spacing steps: 4, 8, 12, 16, 24, 40.
- Every control has a visible focus ring: 2px `--accent`, offset 2px. Hit
  targets are at least 44px on touch screens. Motion respects
  `prefers-reduced-motion`.

## Status pills

`● working` grey, `✓ passed` green, `⇄ handoff` grey, `✗ stuck` crimson. A pill
is an outlined tinted chip with a mono word; the symbol comes first.

## Voice

Calm and plain, like a good engineer talking to a colleague.

- Say what happened and what to do next, in one short sentence. "Tests passed.
  Committed “Add sign-in”." Not "Awesome! Your code is live!".
- No exclamation marks, no emoji, no hype words (seamless, supercharge,
  revolutionary, magic), no blame ("you entered an invalid goal").
- Use the user's words for things: goal, task, change, provider. Raw error text
  stays behind a "Details" control.
- Numbers are exact: "$0.14", "3 of 5 done", not "a few".

## Terminal

Same tokens as truecolor: `◈ Atrui` header in bold text with the diamond in the
accent; selected tab accent; ✓ accent; ✗ alert. On light terminals the colours
darken to keep 4.5:1, and with `NO_COLOR` the symbols and words alone carry the
meaning.

## Credit line

Every surface that has a footer, a help screen or a closing section carries the
same two sentences, in this order and these words:

- **Star this on GitHub** (links to `github.com/koryei/atrui`)
- **Made by Aarav Banshiwala / Koryei** · `koryei.tech` · `aarav.wtf`

Set it in the muted text colour, one quiet line, never a banner or a pop-up.
Keep it when you rebuild a footer. On a narrow screen the domains may drop
first, then the second sentence; "Star this on GitHub" stays.
