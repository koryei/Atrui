// Pulse is what the inspector shows when nothing is open: how much of the
// swarm is working right now, what the last hour looked like, and where a
// task's minutes go. It replaces an empty "Nothing is selected" with the one
// picture an owner glances at to know whether things are moving.
//
// Every figure comes from the status the daemon already sends; nothing here is
// estimated. A part with no data says so in words instead of drawing zeros.

import { h, mount } from "../dom.js";
import { roll } from "../motion.js";

const NS = "http://www.w3.org/2000/svg";

function svg(tag, attrs) {
  const el = document.createElementNS(NS, tag);
  for (const [key, value] of Object.entries(attrs || {})) el.setAttribute(key, String(value));
  return el;
}

function money(usd) {
  return "$" + Number(usd || 0).toFixed(2);
}

// ---- how many agents are at work -------------------------------------------

// capacity is how many runs the accounts allow at once. Without API accounts
// (CLI seats only) the number of agents the swarm knows stands in.
function capacity(state) {
  const accounts = state.accounts || [];
  const slots = accounts.reduce((sum, a) => sum + Number(a.max_concurrent || 0), 0);
  if (slots > 0) return slots;
  return Math.max(1, (state.swarm?.agents || []).length);
}

function atWork(state) {
  const live = new Set(["working", "testing", "thinking", "reading", "writing"]);
  return (state.swarm?.agents || []).filter((a) => live.has(String(a.state || "").toLowerCase())).length;
}

// gauge draws a 220-degree arc of short ticks, lit up to the share in use.
// Ticks rather than a solid arc: each one is a slot, so the count can be read.
function gauge(used, cap) {
  const ticks = 41;
  const lit = cap > 0 ? Math.round((Math.min(used, cap) / cap) * ticks) : 0;
  const el = svg("svg", { viewBox: "0 0 200 132", class: "pulse-gauge__arc", "aria-hidden": "true", focusable: "false" });
  // The arc opens downward: it starts at 200 degrees (lower left) and runs
  // 220 degrees over the top to -20 (lower right).
  const start = 200;
  const span = 220;
  for (let i = 0; i < ticks; i++) {
    const angle = ((start - (i / (ticks - 1)) * span) * Math.PI) / 180;
    const cos = Math.cos(angle);
    const sin = Math.sin(angle);
    const inner = 72;
    const outer = 88;
    el.appendChild(
      svg("line", {
        x1: (100 + inner * cos).toFixed(2),
        y1: (100 - inner * sin).toFixed(2),
        x2: (100 + outer * cos).toFixed(2),
        y2: (100 - outer * sin).toFixed(2),
        class: i < lit ? "pulse-gauge__tick pulse-gauge__tick--on" : "pulse-gauge__tick",
      }),
    );
  }
  return el;
}

function liveNow(state) {
  const cap = capacity(state);
  const used = atWork(state);
  const projects = state.projects || [];
  const waiting = projects.reduce((sum, p) => sum + Number(p.todo || 0), 0);
  const blocked = projects.reduce((sum, p) => sum + Number(p.blocked || 0), 0);
  const commits = state.kpis ? Number(state.kpis.commits || 0) : null;
  const spent = Number(state.budget?.spent_today_usd || 0);
  const label = `${used} of ${cap} ${cap === 1 ? "slot" : "slots"} working`;
  return h(
    "section",
    { class: "pulse-block", "aria-labelledby": "pulse-live" },
    h("h2", { class: "pulse-block__title", id: "pulse-live" }, "Live now"),
    h(
      "div",
      { class: "pulse-gauge", role: "img", "aria-label": label },
      gauge(used, cap),
      h(
        "div",
        { class: "pulse-gauge__read" },
        roll(String(used), "pulse-used", { class: "pulse-gauge__value num" }),
        h("span", { class: "pulse-gauge__unit" }, used === 1 ? "agent at work" : "agents at work"),
      ),
      h("span", { class: "pulse-gauge__min num", "aria-hidden": "true" }, "0"),
      h("span", { class: "pulse-gauge__max num", "aria-hidden": "true" }, `${cap} ${cap === 1 ? "slot" : "slots"}`),
    ),
    h(
      "dl",
      { class: "pulse-facts" },
      fact("Waiting to start", String(waiting), "dim"),
      fact("Needs a person", String(blocked), blocked ? "bad" : "dim"),
      commits === null ? null : fact("Merged, last 24 h", String(commits), "ok"),
      fact("Spent today", money(spent), "warn"),
    ),
  );
}

function fact(label, value, tone) {
  return h(
    "div",
    { class: "pulse-fact" },
    h("dt", null, h("span", { class: `pulse-fact__key pulse-fact__key--${tone}`, "aria-hidden": "true" }), label),
    h("dd", { class: "num" }, roll(value, "pulse-" + label)),
  );
}

// ---- the last hour, one column per two minutes -------------------------------

const WINDOW_MIN = 60;
const BIN_MIN = 2;
const KINDS = ["done", "problem", "work", "plan"]; // stacked bottom to top
const KIND_WORDS = { done: "merged", problem: "problems", work: "work", plan: "plans" };

// columnTitle is what one column says when pointed at: its minutes and what
// happened in them. The strip's own label carries the totals for everyone.
function columnTitle(column, binsAgo) {
  const from = binsAgo * BIN_MIN;
  const when = from === 0 ? "In the last 2 minutes" : `${from} to ${from + BIN_MIN} minutes ago`;
  const what = KINDS.filter((k) => column[k]).map((k) => `${column[k]} ${KIND_WORDS[k]}`);
  return `${when}: ${what.length ? what.join(", ") : "nothing"}`;
}

function hourStrip(state) {
  const now = Date.parse(state.generated_at) || Date.now();
  const bins = WINDOW_MIN / BIN_MIN;
  const columns = Array.from({ length: bins }, () => ({ done: 0, problem: 0, work: 0, plan: 0 }));
  const totals = { done: 0, problem: 0, work: 0, plan: 0 };
  for (const line of state.activity || []) {
    if (line.cost_only) continue;
    const kind = line.kind === "info" ? "plan" : line.kind;
    if (!(kind in totals)) continue;
    const age = (now - Date.parse(line.at)) / 60000;
    if (!(age >= 0 && age < WINDOW_MIN)) continue;
    const index = bins - 1 - Math.floor(age / BIN_MIN);
    columns[index][kind] += 1;
    totals[kind] += 1;
  }
  const any = KINDS.some((k) => totals[k] > 0);
  const summary = KINDS.filter((k) => totals[k]).map((k) => `${totals[k]} ${KIND_WORDS[k]}`).join(", ");
  return h(
    "section",
    { class: "pulse-block", "aria-labelledby": "pulse-hour" },
    h("h2", { class: "pulse-block__title", id: "pulse-hour" }, "The last hour"),
    any
      ? [
          h(
            "div",
            { class: "pulse-strip", role: "img", "aria-label": `The last hour: ${summary}.` },
            columns.map((column, i) =>
              h(
                "span",
                { class: "pulse-strip__col", title: columnTitle(column, bins - 1 - i) },
                KINDS.flatMap((kind) =>
                  Array.from({ length: Math.min(column[kind], 6) }, () => h("span", { class: `pulse-strip__dot pulse-strip__dot--${kind}` })),
                ),
              ),
            ),
          ),
          h(
            "div",
            { class: "pulse-strip__axis", "aria-hidden": "true" },
            h("span", null, "60 min ago"),
            h("span", null, "now"),
          ),
          h(
            "ul",
            { class: "pulse-legend" },
            KINDS.filter((k) => totals[k]).map((k) =>
              h("li", null, h("span", { class: `pulse-strip__dot pulse-strip__dot--${k}`, "aria-hidden": "true" }), `${totals[k]} ${KIND_WORDS[k]}`),
            ),
          ),
        ]
      : h("p", { class: "pulse-empty" }, "Nothing has happened in the last hour."),
  );
}

// ---- where a task's minutes go --------------------------------------------

const STAGES = [
  ["agent", "Agent writing"],
  ["gate", "Tests"],
  ["workspace", "Setup"],
];

function stageBar(state) {
  const seconds = state.kpis?.stage_seconds || {};
  const total = STAGES.reduce((sum, [key]) => sum + Number(seconds[key] || 0), 0);
  if (!(total > 0)) return null;
  const parts = STAGES.map(([key, word]) => ({ key, word, value: Number(seconds[key] || 0) })).filter((p) => p.value > 0);
  const share = (p) => Math.round((p.value / total) * 100);
  const time = (s) => (s >= 90 ? `${Math.round(s / 60)} min` : `${Math.round(s)} s`);
  return h(
    "section",
    { class: "pulse-block", "aria-labelledby": "pulse-stage" },
    h(
      "h2",
      { class: "pulse-block__title", id: "pulse-stage" },
      "A task's time",
      h("span", { class: "pulse-block__aside num" }, time(total) + " on average"),
    ),
    h(
      "div",
      { class: "pulse-stage", role: "img", "aria-label": parts.map((p) => `${p.word} ${share(p)}%`).join(", ") },
      parts.map((p) => h("span", { class: `pulse-stage__part pulse-stage__part--${p.key}`, style: `flex-grow:${p.value}` })),
    ),
    h(
      "ul",
      { class: "pulse-legend" },
      parts.map((p) =>
        h(
          "li",
          null,
          h("span", { class: `pulse-stage__swatch pulse-stage__part--${p.key}`, "aria-hidden": "true" }),
          p.word,
          h("span", { class: "num pulse-legend__value" }, `${share(p)}%`),
        ),
      ),
    ),
  );
}

export function render(el, ctx) {
  // The daemon's picture lives under state.status; before the first answer
  // there is nothing to measure, so only the hint is shown.
  const status = ctx.state.status;
  mount(
    el,
    h(
      "div",
      { class: "pulse", "data-view": "pulse" },
      status ? [liveNow(status), hourStrip(status), stageBar(status)] : null,
      h("p", { class: "pulse-hint" }, "Open a goal to see its tasks, or a change in the feed to see what it did."),
    ),
  );
}
