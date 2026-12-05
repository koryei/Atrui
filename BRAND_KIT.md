# Atrui brand kit: Obsidian Forge

One look for the terminal screen, the dashboard on `:28784` and atrui.tech.
Atrui loads this file into every worker's instructions when it is in a
project's root, so anything built for a project follows it. Keep it short.

## Seven principles

1. **Co-architect, never vibe code.** Read this kit, the spec and the package
   contracts first, say the plan in plain words, change only what the task
   allows, and ship nothing the tests do not pass. Use the tokens and parts
   that exist; do not invent new ones.
2. **Sub-millisecond responsiveness.** A live number never moves the layout:
   timers, counters and `$` meters use `tabular-nums`. The screen updates the
   moment an event arrives (the terminal's messages, the dashboard's live
   stream); local data never shows a spinner and no animation runs past
   200ms. Show a latency figure only when it was measured.
3. **Calm obsidian hierarchy.** One dark canvas, one raised surface, 1px
   hairlines, one amber accent. Hierarchy comes from size, weight and spacing,
   never from shadows, glows or gradients.
4. **Progressive disclosure.** The default view is the plain-English feed.
   Raw diffs, traces and error text sit behind `Ctrl+D` or a "Details" control,
   never in a primary view.
5. **Single-viewport discipline.** A primary screen fits one viewport (`100dvh`
   on the web, the terminal's own height) with no page scroll on desktop.
   Long lists scroll inside their own panel.
6. **Spatial and multiplayer clarity.** Show where things are and who is
   there: work grouped by project, one pane per agent, people online as cyan
   initials with "you" ringed in amber, handoffs drawn in cyan between the two
   sides.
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
- The mark (`site/assets/logo.svg`, `site/assets/favicon.svg`) is one amber
  orchestrator node branching into three parallel worker nodes. Do not recolour,
  rotate, outline, add a glow or put words inside it.
- Headers: web and site show the mark, then `Atrui` in Inter 700. The terminal
  shows `◈ Atrui`.

## Colour

Dark only. Flat fills and 1px hairlines: no gradients, no glows, no drop
shadows, no pure black or pure white.

| Token | Hex | Use |
| --- | --- | --- |
| `--obsidian` | `#09090B` | page and terminal base |
| `--panel` | `#111114` | cards, inputs, raised surfaces |
| `--hairline` | `#222228` | every border and divider, 1px |
| `--text` | `#ECECEF` | body text |
| `--muted` | `#9B9BA6` | secondary text, labels |
| `--dim` | `#858590` | tertiary text, never below this |
| `--amber` (Forge Amber) | `#F59E0B` | the one primary accent: selection, focus, in progress, the main button |
| `--emerald` (Signal Emerald) | `#10B981` | passed, merged, done, live |
| `--cyan` (Electric Cyan) | `#38BDF8` | collaboration: messages and handoffs between agents, people online |
| `--crimson` | `#EF4444` | needs a person: failed, stuck, destructive, the second tap of a safety control |

Rules:

- Amber is the only accent on a screen. Emerald, cyan and crimson carry state and
  never decorate.
- State is never colour alone: pair it with a symbol or a word (`✓ passed`,
  `✗ stuck`, `● working`).
- Text on amber is `--obsidian`. Body text must meet 4.5:1; every colour above
  does on `--obsidian` and `--panel`, except `--hairline`, which is only for
  borders.
- Tints are the colour at 12% opacity for a status pill background, and the
  colour at 50% for its border.

```css
:root {
  --obsidian: #09090B; --panel: #111114; --hairline: #222228;
  --text: #ECECEF; --muted: #9B9BA6; --dim: #858590;
  --amber: #F59E0B; --emerald: #10B981; --cyan: #38BDF8; --crimson: #EF4444;
  --sans: "Inter", ui-sans-serif, system-ui, sans-serif;
  --mono: "JetBrains Mono", ui-monospace, "SF Mono", Menlo, monospace;
}
```

## Type

- **Inter** for interface text and headlines. **JetBrains Mono** for code, file
  paths, commit ids, commands, timers and money.
- Every number that changes or lines up uses `font-variant-numeric:
  tabular-nums`.
- Body 15px/1.5. Labels 13px; dense product chrome (tabs, tags, timestamps) never goes below 12px. Weights 400, 500, 600, 700 only. No letter-spaced
  capitals, no italics for emphasis.

## Shape

- Radius: 10px for panels and inputs, 999px for pills, 6px for small chips.
- Borders are always `--hairline`. Spacing steps: 4, 8, 12, 16, 24, 40.
- Every control has a visible focus ring: 2px `--amber`, offset 2px. Hit
  targets are at least 44px on touch screens. Motion respects
  `prefers-reduced-motion`.

## Status pills

`● working` amber, `✓ passed` emerald, `⇄ handoff` cyan, `✗ stuck` crimson. A pill
is a tinted background, a 1px border at 50% and 13px text; the symbol comes first.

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

Same tokens as truecolor: `◈ Atrui` header in bold text with the diamond in
amber; selected tab amber; ✓ emerald; handoff lines cyan; ✗ crimson. On light
terminals the colours darken to keep 4.5:1, and with `NO_COLOR` the symbols and
words alone carry the meaning.

## Credit line

Every surface that has a footer, a help screen or a closing section carries the
same two sentences, in this order and these words:

- **Star this on GitHub** (links to `github.com/koryei/atrui`)
- **Made by Aarav Banshiwala / Koryei** · `koryei.tech` · `aarav.wtf`

Set it in the muted text colour, one quiet line, never a banner or a pop-up.
Keep it when you rebuild a footer. On a narrow screen the domains may drop
first, then the second sentence; "Star this on GitHub" stays.

