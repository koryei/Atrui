// The overview: the one page an owner opens to know how things stand.
//
// Top to bottom, in the order a person asks the questions:
//   1. four key numbers       is it working, and what is it costing?
//   2. what needs you         only when something is waiting on a person
//   3. two charts             the last day, hour by hour
//   4. the goals              every goal, with its state and progress
//   5. recent activity        the last few things that happened
//
// A goal opens in the drawer on the right (views/goals.js); nothing here
// changes anything by itself.

import { h, mount } from "../dom.js";
import { icon } from "../icons.js";
import { visibleThreads } from "../store.js";
import { commitsChart, count, delta, halves, kpiPanel, money, spendChart } from "./charts.js";
import { doneCount, goalBar, goalState, slug } from "./goals.js";
import { render as renderNeeds } from "./needs.js";
import { render as renderFeed } from "./feed.js";

// ---- the four key numbers ----------------------------------------------------

function capacity(status) {
  const slots = (status.accounts || []).reduce((sum, a) => sum + Number(a.max_concurrent || 0), 0);
  return slots > 0 ? slots : Math.max(1, (status.swarm?.agents || []).length);
}

function atWork(status) {
  const live = new Set(["working", "testing", "thinking", "reading", "writing"]);
  return (status.swarm?.agents || []).filter((a) => live.has(String(a.state || "").toLowerCase())).length;
}

function keyNumbers(status) {
  const kpis = status.kpis || null;
  const split = kpis ? halves(kpis) : null;
  const budget = status.budget || {};
  const spent = Number(budget.spent_today_usd || 0);
  const cap = Number(budget.daily_budget_usd || 0);
  const waiting = (status.threads || []).filter((t) => t.needs_you).length + (status.recovery ? 1 : 0);
  const queued = (status.projects || []).reduce((sum, p) => sum + Number(p.todo || 0), 0);
  const slots = capacity(status);
  return kpiPanel("At a glance", [
    {
      name: "Agents working",
      iconName: "swarm",
      tone: "neutral",
      value: String(atWork(status)),
      note: `of ${slots} ${slots === 1 ? "slot" : "slots"} · ${queued} queued`,
      change: null,
    },
    {
      name: "Commits",
      iconName: "commit",
      tone: "ok",
      value: kpis ? count(kpis.commits) : "—",
      note: "last 24 hours",
      change: split && delta(split.before.commits, split.after.commits, "up"),
    },
    {
      name: "Needs you",
      iconName: "alert",
      tone: waiting ? "bad" : "ok",
      value: String(waiting),
      note: waiting ? (waiting === 1 ? "goal waiting for an answer" : "goals waiting for an answer") : "nothing is waiting",
      change: null,
    },
    {
      name: "Spent today",
      iconName: "spend",
      tone: "warn",
      value: money(spent),
      note: cap > 0 ? `of ${money(cap)} a day` : "no daily limit",
      change: split && delta(split.before.spent, split.after.spent, "down"),
    },
  ]);
}

// ---- the goals table ------------------------------------------------------------

// The table's own search lives outside the DOM: the page is rebuilt on every
// stream frame, and a search that forgot itself would undo what was typed.
let search = "";
let redraw = () => {};
const searchField = h("input", {
  type: "search",
  class: "field table-search",
  placeholder: "Search goals",
  "aria-label": "Search goals",
  autocomplete: "off",
  oninput: () => {
    search = searchField.value;
    redraw();
  },
});

// ago is "4 min ago", "2 h ago", "3 d ago" from a time the daemon sent.
function ago(at) {
  const t = Date.parse(at || "");
  if (!Number.isFinite(t)) return "—";
  const min = Math.max(0, Math.round((Date.now() - t) / 60000));
  if (min < 1) return "just now";
  if (min < 60) return `${min} min ago`;
  const hours = Math.round(min / 60);
  if (hours < 24) return `${hours} h ago`;
  return `${Math.round(hours / 24)} d ago`;
}

// goalRow is one goal as a single button, so the whole row is one target and
// Enter opens it. Its spoken name is the row read left to right.
function goalRow(ctx, goal) {
  const state = goalState(goal);
  const open = ctx.state.selectedGoal === goal.id;
  const done = doneCount(goal);
  return h(
    "li",
    null,
    h(
      "button",
      {
        type: "button",
        class: "goals-table__row" + (open ? " goals-table__row--open" : ""),
        "data-goal": goal.id,
        "aria-expanded": open ? "true" : "false",
        "aria-controls": "inspector",
        onclick: () => ctx.actions.selectGoal(open ? "" : goal.id),
      },
      h("span", { class: "goals-table__goal" }, goal.title || goal.id),
      h("span", { class: "goals-table__project" }, goal.project || "—"),
      h(
        "span",
        { class: "goals-table__state" },
        h("span", { class: `pill pill--${state.tone || "warn"} goal-pill--${slug(goal.state)}` }, h("span", { "aria-hidden": "true" }, state.glyph), " " + state.word),
      ),
      h("span", { class: "goals-table__progress" }, goalBar(goal), h("span", { class: "goals-table__count num" }, done || "no tasks yet")),
      h("span", { class: "goals-table__when num" }, ago(goal.created)),
      h("span", { class: "goals-table__open", "aria-hidden": "true" }, "›"),
    ),
  );
}

function goalsTable(ctx) {
  const needle = search.trim().toLowerCase();
  const all = visibleThreads();
  const goals = all.filter((g) => !needle || `${g.title || ""} ${g.project || ""} ${g.state || ""}`.toLowerCase().includes(needle));
  let body;
  if (!all.length) {
    body = h("p", { class: "table-empty" }, "No goals yet. Switch the prompt below to Build and describe what you want made.");
  } else if (!goals.length) {
    body = h("p", { class: "table-empty" }, `No goal matches “${search.trim()}”.`);
  } else {
    body = h("ol", { class: "goals-table__rows" }, goals.map((g) => goalRow(ctx, g)));
  }
  if (searchField.value !== search) searchField.value = search;
  return h(
    "section",
    { class: "panel table-panel", "aria-label": "Goals" },
    h(
      "div",
      { class: "table-panel__head" },
      h("h2", { class: "panel__title" }, "Goals", h("span", { class: "panel__count num" }, String(all.length))),
      h("label", { class: "table-search__wrap" }, icon("search", 14), searchField),
    ),
    all.length
      ? h(
          "div",
          { class: "goals-table__head", "aria-hidden": "true" },
          h("span", null, "Goal"),
          h("span", null, "Project"),
          h("span", null, "Status"),
          h("span", null, "Tasks done"),
          h("span", null, "Started"),
          h("span", null, ""),
        )
      : null,
    body,
  );
}

// ---- recent activity --------------------------------------------------------------

function activityPanel() {
  return h(
    "section",
    { class: "panel activity-panel", "aria-label": "Recent activity" },
    h("h2", { class: "panel__title" }, "Recent activity"),
    h("div", { id: "feed-slot" }),
  );
}

// ---- the page -------------------------------------------------------------------------

export function render(el, ctx) {
  const status = ctx.state.status;
  if (!status) {
    mount(el, h("section", { class: "overview" }, h("p", { class: "table-empty" }, "Waiting for the daemon’s first picture…")));
    return;
  }
  const kpis = status.kpis || null;
  const charts = kpis ? [commitsChart(kpis), spendChart(kpis)].filter(Boolean) : [];

  // The search field keeps the keyboard and its caret across a rebuild.
  const searching = document.activeElement === searchField;
  const caret = searching ? searchField.selectionStart : null;

  mount(
    el,
    h(
      "section",
      { class: "overview", "aria-label": "Overview" },
      h("h1", { class: "view__title" }, "Overview"),
      keyNumbers(status),
      h("div", { id: "needs-slot" }),
      charts.length ? h("div", { class: "overview__charts" }, charts) : null,
      goalsTable(ctx),
      activityPanel(),
    ),
  );
  renderNeeds(document.getElementById("needs-slot"), ctx);
  renderFeed(document.getElementById("feed-slot"), { ...ctx, feedLimit: 8 });
  redraw = () => render(el, ctx);

  if (searching) {
    searchField.focus();
    searchField.setSelectionRange(caret, caret);
  }
}
