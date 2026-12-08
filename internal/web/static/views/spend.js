// Spend and settings: today's money, the providers, the scorecard, and the
// daily budget each project may use.
//
// Both renders are pure views over ctx.state. The only change either makes is
// a budget Save, which goes through ctx.actions.

import { h, mount } from "../dom.js";
import { icon } from "../icons.js";
import { roll } from "../motion.js";

// ---- formatting ----------------------------------------------------------

function money(usd) {
  return "$" + Number(usd || 0).toFixed(2);
}

// pct turns a 0..100 figure into "88%" or "92.5%".
function pct(value) {
  const n = Number(value || 0);
  const rounded = Math.round(n * 10) / 10;
  return (Number.isInteger(rounded) ? String(rounded) : rounded.toFixed(1)) + "%";
}

function count(n) {
  return Number(n || 0).toLocaleString();
}

// days is the short form of a number of days, or "" when there is nothing to
// show yet.
function days(value) {
  const n = Number(value || 0);
  if (!(n > 0)) return "";
  return String(n >= 10 ? Math.round(n) : Math.round(n * 10) / 10);
}

function fact(label, value, iconName) {
  return h(
    "span",
    { class: "spend-fact" },
    h("span", { class: "spend-fact__label" }, icon(iconName || "dot", 13), label),
    h("span", { class: "spend-fact__value num" }, roll(value, "fact-" + label)),
  );
}

// ---- the day's money -----------------------------------------------------

function hero(budget) {
  const spent = Number(budget.spent_today_usd || 0);
  const cap = Number(budget.daily_budget_usd || 0);
  const held = Number(budget.held_today_usd || 0);
  const ratio = cap > 0 ? Math.min(1, spent / cap) : 0;
  const over = cap > 0 && spent > cap;

  // A meter of separate segments rather than one solid bar: the filled count
  // is what changes, so an update never re-lays-out the row.
  const segments = 48;
  const filled = Math.round(ratio * segments);
  const bar = h("div", {
    class: "meter" + (over ? " meter--over" : ""),
    role: "progressbar",
    "aria-label": "Spent today of the daily budget",
    "aria-valuemin": "0",
    "aria-valuemax": String(Math.max(cap, spent)),
    "aria-valuenow": String(Math.round(spent * 100) / 100),
  });
  for (let i = 0; i < segments; i++) {
    bar.appendChild(h("span", { class: i < filled ? "meter__dot meter__dot--on" : "meter__dot" }));
  }

  const facts = [];
  if (cap > 0) facts.push(fact("Left today", money(budget.remaining_today_usd), "spend"));
  if (Number(budget.burn_per_day_usd) > 0) facts.push(fact("Burn a day", money(budget.burn_per_day_usd), "wave"));
  if (days(budget.days_left_at_burn)) facts.push(fact("Days left", days(budget.days_left_at_burn), "clock"));
  if (Number(budget.total_budget_usd) > 0) facts.push(fact("Left in total", money(budget.remaining_total_usd), "spend"));

  return h(
    "section",
    { class: "panel spend__hero", "aria-label": "Today's spending" },
    h(
      "p",
      { class: "spend__figure" },
      roll(money(spent), "spend-today", { class: "spend__figure-amount num" }),
      h(
        "span",
        { class: "spend__figure-of" },
        cap > 0 ? [" of ", h("span", { class: "num" }, money(cap)), " today"] : " today",
      ),
    ),
    cap > 0 ? bar : null,
    cap > 0 ? null : h("p", { class: "spend__note muted" }, "No daily limit is set for this daemon."),
    facts.length ? h("div", { class: "spend__facts" }, facts) : null,
    over
      ? h(
          "p",
          { class: "spend__over" },
          h("span", { class: "pill pill--bad" }, "✗ over the daily limit"),
          h("span", { class: "muted" }, "Atrui pauses spending until midnight UTC."),
        )
      : null,
    // Held is set aside for runs that are still finishing. It is never added
    // to what was spent, and the sentence says so.
    held > 0
      ? h(
          "p",
          { class: "spend__held" },
          h("span", { class: "pill" }, "◷ set aside"),
          h("span", { class: "spend__held-amount num" }, money(held)),
          h(
            "span",
            { class: "muted" },
            "for runs that are still finishing. It is not part of the ",
            h("span", { class: "num" }, money(spent)),
            " spent.",
          ),
        )
      : null,
  );
}

// ---- providers -----------------------------------------------------------

function providerState(state) {
  switch (state) {
    case "ready":
      return { mark: "✓", word: "Ready", tone: "pill--ok" };
    case "busy":
      return { mark: "●", word: "Busy", tone: "pill--warn" };
    case "resting":
      return { mark: "◷", word: "Resting", tone: "" };
    case "out of budget":
      return { mark: "✗", word: "Out of budget", tone: "pill--bad" };
    default:
      return { mark: "●", word: state || "Unknown", tone: "" };
  }
}

// providerRow is one line of the accounts table: the name, its state as a
// pill, how many runs it has going, a tile meter of today's cap and the money.
function providerRow(provider) {
  const state = providerState(provider.state);
  const spent = Number(provider.spent_today_usd || 0);
  const held = Number(provider.held_today_usd || 0);
  const cap = Number(provider.daily_cap_usd || 0);
  const active = Number(provider.active || 0);
  return h(
    "tr",
    { class: "accounts__row" },
    h(
      "th",
      { scope: "row", class: "accounts__name" },
      h("span", null, provider.name || "Provider"),
      provider.detail ? h("span", { class: "accounts__detail" }, provider.detail) : null,
    ),
    h("td", { class: "accounts__state" }, h("span", { class: "pill" + (state.tone ? " " + state.tone : "") }, state.mark + " " + state.word)),
    h("td", { class: "accounts__active num", "data-label": "Working" }, active > 0 ? String(active) : "—"),
    h(
      "td",
      { class: "accounts__meter" },
      cap > 0
        ? cells([{ key: "spent", value: spent }, { key: "held", value: held }, { key: "rest", value: Math.max(0, cap - spent - held) }], 30)
        : h("span", { class: "muted" }, "no daily cap"),
    ),
    h(
      "td",
      { class: "accounts__money" },
      h("span", { class: "num" }, money(spent)),
      cap > 0 ? h("span", { class: "accounts__cap num" }, " / " + money(cap)) : null,
      held > 0
        ? h(
            "span",
            { class: "accounts__held", title: "Set aside for runs still finishing; never added to what is spent" },
            "◷ ",
            h("span", { class: "num" }, money(held)),
            " set aside",
          )
        : null,
    ),
  );
}

function providersPanel(providers) {
  return h(
    "section",
    { class: "panel spend-section", "aria-label": "Providers" },
    h(
      "div",
      { class: "spend-section__head" },
      h("h2", { class: "spend-section__title" }, "Providers"),
      providers.length ? h("span", { class: "spend-section__note" }, providers.length + " connected") : null,
    ),
    providers.length
      ? h(
          "div",
          { class: "accounts__wrap" },
          h(
            "table",
            { class: "accounts" },
            h(
              "thead",
              null,
              h(
                "tr",
                null,
                h("th", { scope: "col" }, "Provider"),
                h("th", { scope: "col" }, "State"),
                h("th", { scope: "col" }, "Working"),
                h("th", { scope: "col" }, "Today's cap"),
                h("th", { scope: "col" }, "Spent"),
              ),
            ),
            h("tbody", null, providers.map(providerRow)),
          ),
        )
      : h("p", { class: "spend-empty muted" }, "No providers are connected yet. Connect one from the terminal with atrui connect."),
  );
}

// ---- the last 24 hours -------------------------------------------------

// projectSpend prefers the scorecard's own split, and falls back to each
// project's spent-today figure when there is no scorecard.
function projectSpend(kpis, projects) {
  const fromScorecard = kpis && kpis.spend_by_project ? Object.entries(kpis.spend_by_project) : [];
  const rows = fromScorecard.length
    ? fromScorecard
    : projects.filter((p) => Number(p.spent_today_usd) > 0).map((p) => [p.name || "Project", Number(p.spent_today_usd)]);
  return rows.filter(([, usd]) => Number(usd) > 0).sort((a, b) => Number(b[1]) - Number(a[1]));
}

// cells draws a row of small tiles split by share, a meter you can count.
// parts is [{ key, value }]; each part gets its share of the tiles, and a part
// with any value at all gets at least one, so a small amount never vanishes.
function cells(parts, total = 60) {
  const row = h("span", { class: "cells", "aria-hidden": "true" });
  const sum = parts.reduce((acc, p) => acc + Math.max(0, Number(p.value) || 0), 0);
  const counts = parts.map((p) => (sum > 0 && p.value > 0 ? Math.max(1, Math.round((p.value / sum) * total)) : 0));
  // Rounding can overshoot by a tile or two; take them back from the largest.
  let over = counts.reduce((a, b) => a + b, 0) - total;
  while (over > 0) {
    counts[counts.indexOf(Math.max(...counts))] -= 1;
    over -= 1;
  }
  parts.forEach((p, i) => {
    for (let n = 0; n < counts[i]; n++) row.appendChild(h("span", { class: `cells__cell cells__cell--${p.key}` }));
  });
  for (let n = counts.reduce((a, b) => a + b, 0); n < total; n++) row.appendChild(h("span", { class: "cells__cell" }));
  return row;
}

// ---- the last day, hour by hour --------------------------------------------

// halves sums the scorecard's hours into the last 12 and the 12 before them,
// which is what every tile's arrow compares. Without hours there is no arrow.
function halves(kpis) {
  const hours = Array.isArray(kpis.hours) ? kpis.hours : [];
  if (hours.length < 2) return null;
  const mid = Math.floor(hours.length / 2);
  const sum = (list) =>
    list.reduce(
      (acc, x) => ({
        commits: acc.commits + Number(x.commits || 0),
        failed: acc.failed + Number(x.failed || 0),
        spent: acc.spent + Number(x.spent_usd || 0),
      }),
      { commits: 0, failed: 0, spent: 0 },
    );
  return { before: sum(hours.slice(0, mid)), after: sum(hours.slice(mid)) };
}

// delta is the arrow under a tile: which way a figure moved between the two
// halves of the day, and whether that way is good. better says which way is
// good for this figure ("up" for commits, "down" for failures and cost).
function delta(before, after, better) {
  if (!(before > 0) && !(after > 0)) return null;
  if (!(before > 0)) return { dir: "up", text: "new", good: better === "up" };
  const change = Math.round(((after - before) / before) * 100);
  if (change === 0) return { dir: "flat", text: "0%", good: true };
  const dir = change > 0 ? "up" : "down";
  return { dir, text: Math.abs(change) + "%", good: dir === better };
}

// tile is one KPI: an icon chip, the figure in the pixel face, what it means,
// and the arrow against the 12 hours before.
function tile({ name, iconName, tone, value, note, change }) {
  const arrow = change
    ? h(
        "span",
        {
          class: `kpi__delta kpi__delta--${change.good ? "good" : "bad"}`,
          title: "Last 12 hours against the 12 before",
        },
        change.dir === "up" ? "▲" : change.dir === "down" ? "▼" : "■",
        " ",
        h("span", { class: "num" }, change.text),
      )
    : null;
  return h(
    "div",
    { class: "kpi" },
    h(
      "p",
      { class: "kpi__head" },
      h("span", { class: `kpi__chip kpi__chip--${tone}`, "aria-hidden": "true" }, icon(iconName, 14)),
      name,
    ),
    h("p", { class: "kpi__value num" }, roll(value, "kpi-" + name)),
    h("p", { class: "kpi__foot" }, h("span", { class: "kpi__note" }, note), arrow),
  );
}

// kpiStrip is the four figures that say how the last day went. A share or an
// average with no commits behind it would be made up, so those say so.
function kpiStrip(kpis) {
  const split = halves(kpis);
  const commits = Number(kpis.commits || 0);
  const spent = Number(kpis.merged_usd || 0) + Number(kpis.wasted_usd || 0);
  const failed = split ? split.before.failed + split.after.failed : null;
  const perCommit = (half) => (half.commits > 0 ? half.spent / half.commits : 0);
  const tiles = [
    {
      name: "Commits",
      iconName: "commit",
      tone: "ok",
      value: count(commits),
      note: Number(kpis.commits_per_hour) > 0 ? `${kpis.commits_per_hour} an hour` : "last 24 hours",
      change: split && delta(split.before.commits, split.after.commits, "up"),
    },
    {
      name: "First pass",
      iconName: "check",
      tone: "cyan",
      value: commits > 0 ? pct(kpis.first_pass_pct) : "—",
      note: commits > 0 ? "merged on the first try" : "waits for a commit",
      change: null,
    },
    {
      name: "Failed tries",
      iconName: "cross",
      tone: "bad",
      value: failed === null ? "—" : count(failed),
      note: "did not pass the tests",
      change: split && delta(split.before.failed, split.after.failed, "down"),
    },
    {
      name: "Cost per commit",
      iconName: "spend",
      tone: "warn",
      value: commits > 0 ? money(kpis.cost_per_commit_usd) : "—",
      note: commits > 0 ? `${money(spent)} in 24 hours` : "waits for a commit",
      change: split && delta(perCommit(split.before), perCommit(split.after), "down"),
    },
  ];
  return h("section", { class: "panel kpis", "aria-label": "The last 24 hours" }, tiles.map(tile));
}

// ROWS is how many dots tall the chart is; each lit dot is a share of the
// busiest hour's spending.
const ROWS = 10;

// hourLabel is a clock hour in the viewer's own time, "14:00".
function hourLabel(start) {
  const at = new Date(start);
  return Number.isNaN(at.getTime()) ? "" : String(at.getHours()).padStart(2, "0") + ":00";
}

// activityChart draws the day's spending as a field of dots, one column per
// hour, lit up to the hour's share of the busiest one, with the outline of the
// same figures drawn as a line over the lit tops. Under it, one row marks each
// hour's commits (emerald) and failed tries (crimson), so money and outcome
// can be read in the same column.
function activityChart(kpis) {
  const hours = Array.isArray(kpis.hours) ? kpis.hours : [];
  if (!hours.length) return null;
  const top = Math.max(...hours.map((x) => Number(x.spent_usd || 0)));
  const busiest = hours.reduce((a, b) => (Number(b.spent_usd || 0) > Number(a.spent_usd || 0) ? b : a), hours[0]);
  const lit = hours.map((x) => (top > 0 && x.spent_usd > 0 ? Math.max(1, Math.round((x.spent_usd / top) * ROWS)) : 0));
  const total = hours.reduce((acc, x) => acc + Number(x.spent_usd || 0), 0);

  const field = h("div", { class: "dots", style: `--cols:${hours.length}` });
  hours.forEach((x, i) => {
    const col = h("span", {
      class: "dots__col",
      title: `${hourLabel(x.start)}: ${money(x.spent_usd)} spent, ${x.commits || 0} commits, ${x.failed || 0} failed`,
    });
    for (let r = 0; r < ROWS; r++) {
      col.appendChild(h("span", { class: r < lit[i] ? "dots__dot dots__dot--on" : "dots__dot" }));
    }
    field.appendChild(col);
  });

  // The line runs through the top of each lit column, in the same 0..100
  // box the field fills, so it sits on the dots at any width.
  const NS = "http://www.w3.org/2000/svg";
  const line = document.createElementNS(NS, "svg");
  line.setAttribute("class", "dots__line");
  line.setAttribute("viewBox", "0 0 100 100");
  line.setAttribute("preserveAspectRatio", "none");
  line.setAttribute("aria-hidden", "true");
  const points = lit.map((n, i) => `${((i + 0.5) / hours.length) * 100},${100 - (n / ROWS) * 100}`).join(" ");
  const path = document.createElementNS(NS, "polyline");
  path.setAttribute("points", points);
  path.setAttribute("pathLength", "1");
  line.appendChild(path);

  const marks = h("div", { class: "dots__marks", style: `--cols:${hours.length}`, "aria-hidden": "true" });
  for (const x of hours) {
    const cell = h("span", { class: "dots__mark" });
    if (x.commits > 0) cell.appendChild(h("span", { class: "dots__pip dots__pip--ok" }));
    if (x.failed > 0) cell.appendChild(h("span", { class: "dots__pip dots__pip--bad" }));
    marks.appendChild(cell);
  }

  const summary =
    top > 0
      ? `${money(total)} spent over the last 24 hours, most at ${hourLabel(busiest.start)} (${money(busiest.spent_usd)}).`
      : "Nothing was spent in the last 24 hours.";
  return h(
    "section",
    { class: "panel spend-section chart", "aria-label": "Activity by hour" },
    h(
      "div",
      { class: "spend-section__head" },
      h("h2", { class: "spend-section__title" }, "Activity by hour"),
      h(
        "span",
        { class: "chart__legend" },
        h("span", null, h("span", { class: "dots__pip dots__pip--warn", "aria-hidden": "true" }), "spent"),
        h("span", null, h("span", { class: "dots__pip dots__pip--ok", "aria-hidden": "true" }), "commits"),
        h("span", null, h("span", { class: "dots__pip dots__pip--bad", "aria-hidden": "true" }), "failed"),
      ),
    ),
    h(
      "div",
      { class: "chart__body" },
      h(
        "div",
        { class: "chart__scale num", "aria-hidden": "true" },
        h("span", null, money(top)),
        h("span", null, money(top / 2)),
        h("span", null, "$0"),
      ),
      h("div", { class: "chart__plot", role: "img", "aria-label": summary }, field, line, marks),
    ),
    h(
      "div",
      { class: "chart__axis num", "aria-hidden": "true" },
      h("span", null, hourLabel(hours[0].start)),
      h("span", null, hourLabel(hours[Math.floor(hours.length / 2)].start)),
      h("span", null, "now"),
    ),
  );
}

// moneyPanel is where the last day's money went: into commits, into tries
// that did not merge, or set aside for runs that have not settled.
function moneyPanel(kpis) {
  const merged = Number(kpis.merged_usd || 0);
  const wasted = Number(kpis.wasted_usd || 0);
  const held = Number(kpis.held_usd || 0);
  const parts = [
    { key: "merged", value: merged, word: "Bought a commit" },
    { key: "wasted", value: wasted, word: "Did not merge" },
    { key: "held", value: held, word: "Set aside" },
  ];
  const lead =
    merged + wasted > 0
      ? `${pct(100 - Number(kpis.waste_pct || 0))} of the money bought a commit.`
      : "Nothing has been spent in the last 24 hours.";
  return h(
    "section",
    { class: "panel spend-section", "aria-label": "Where the money went" },
    h(
      "div",
      { class: "spend-section__head" },
      h("h2", { class: "spend-section__title" }, "Where the money went"),
      h("span", { class: "spend-section__note" }, "last 24 hours"),
    ),
    h("p", { class: "spend-section__lead" }, lead),
    cells(parts),
    h(
      "ul",
      { class: "spend-legend" },
      parts.map((p) =>
        h(
          "li",
          { class: "spend-legend__row" },
          h("span", { class: `spend-legend__key cells__cell--${p.key}`, "aria-hidden": "true" }),
          h("span", { class: "spend-legend__word" }, p.word),
          h("span", { class: "spend-legend__value num" }, money(p.value)),
        ),
      ),
    ),
  );
}

// projectsPanel is the day's money per project as tile meters on one scale,
// with the lines the merged commits changed underneath.
function projectsPanel(kpis, projects) {
  const rows = projectSpend(kpis, projects);
  const top = rows.length ? Number(rows[0][1]) : 0;
  return h(
    "section",
    { class: "panel spend-section", "aria-label": "By project" },
    h(
      "div",
      { class: "spend-section__head" },
      h("h2", { class: "spend-section__title" }, "By project"),
      h("span", { class: "spend-section__note" }, "last 24 hours"),
    ),
    rows.length
      ? h(
          "ul",
          { class: "spend-bars" },
          rows.map(([name, usd]) =>
            h(
              "li",
              { class: "spend-bar" },
              h("span", { class: "spend-bar__name" }, name),
              h("span", { class: "spend-bar__value num" }, money(usd)),
              cells([{ key: "spent", value: Number(usd) }, { key: "rest", value: Math.max(0, top - Number(usd)) }], 40),
            ),
          ),
        )
      : h("p", { class: "spend-empty muted" }, "No project has spent anything yet."),
    kpis
      ? h(
          "p",
          { class: "spend-lines" },
          h("span", { class: "spend-plus num" }, "+" + count(kpis.lines_added)),
          h("span", { class: "spend-minus num" }, "−" + count(kpis.lines_removed)),
          h("span", { class: "muted" }, "lines changed by merged commits"),
        )
      : null,
  );
}

// ---- entries -------------------------------------------------------------

export function render(el, ctx) {
  const status = ctx.state.status;
  if (!status) {
    mount(
      el,
      h(
        "section",
        { class: "view spend" },
        h("h1", { class: "view__title" }, "Spend"),
        h("p", { class: "spend-empty muted" }, "Waiting for the daemon's first picture…"),
      ),
    );
    return;
  }

  const budget = status.budget || {};
  const providers = status.providers || [];
  const kpis = status.kpis || null;

  mount(
    el,
    h(
      "section",
      { class: "view spend", "aria-label": "Spend" },
      h(
        "header",
        { class: "spend__head" },
        h("h1", { class: "view__title spend__title" }, "Spend"),
        h("p", { class: "spend__sub muted" }, "Today's money, how the last day went, and the providers."),
      ),
      hero(budget),
      kpis ? kpiStrip(kpis) : null,
      kpis ? activityChart(kpis) : null,
      h(
        "div",
        { class: "spend__grid" },
        kpis
          ? moneyPanel(kpis)
          : h(
              "section",
              { class: "panel spend-section" },
              h("p", { class: "spend-empty muted" }, "No scorecard yet. It appears once the daemon has recorded some work."),
            ),
        projectsPanel(kpis, status.projects || []),
      ),
      providersPanel(providers),
    ),
  );
}

// ---- settings ------------------------------------------------------------

// budgetText is the plain number a field starts with: "18", "12.50".
function budgetText(usd) {
  const n = Number(usd || 0);
  return Number.isInteger(n) ? String(n) : n.toFixed(2);
}

function budgetRow(project, drafts, el) {
  const name = project.name || "Project";
  const field = h("input", {
    class: "field budget-row__field",
    type: "text",
    inputmode: "decimal",
    autocomplete: "off",
    spellcheck: "false",
    "aria-label": "Daily budget for " + name + " in dollars",
    value: drafts.has(name) ? drafts.get(name) : budgetText(project.daily_budget_usd),
  });
  const error = h("p", { class: "budget-row__error", role: "alert", hidden: true });
  const saved = h("span", { class: "budget-row__saved", hidden: true }, "✓ saved");
  const save = h("button", { class: "btn budget-row__save", type: "submit" }, "Save");

  const form = h(
    "form",
    { class: "budget-row panel" },
    h(
      "div",
      { class: "budget-row__head" },
      h("span", { class: "budget-row__name" }, name),
      project.path ? h("span", { class: "budget-row__path dim" }, project.path) : null,
    ),
    h(
      "div",
      { class: "budget-row__controls" },
      h("span", { class: "budget-row__label muted" }, "$ a day"),
      field,
      save,
    ),
    h("div", { class: "budget-row__messages" }, saved, error),
  );

  field.addEventListener("input", () => {
    drafts.set(name, field.value);
    error.hidden = true;
    saved.hidden = true;
  });

  form.addEventListener("submit", async (event) => {
    event.preventDefault();
    const raw = field.value.trim();
    const cleaned = raw.replace(/^\$/, "").trim();
    const usd = Number(cleaned);
    if (cleaned === "" || !Number.isFinite(usd) || usd < 0) {
      error.textContent = "Enter a dollar amount of 0 or more, like 18 or 12.50.";
      error.hidden = false;
      saved.hidden = true;
      field.focus();
      return;
    }
    save.disabled = true;
    error.hidden = true;
    try {
      const actions = el.__settingsCtx && el.__settingsCtx.actions;
      if (!actions || typeof actions.setBudget !== "function") throw new Error("Changing the budget is not available here.");
      await actions.setBudget(name, usd);
      drafts.delete(name);
      field.value = budgetText(usd);
      saved.hidden = false;
    } catch (err) {
      error.textContent = (err && err.message) || "The budget could not be saved.";
      error.hidden = false;
      saved.hidden = true;
    } finally {
      save.disabled = false;
    }
  });

  return form;
}

export function renderSettings(el, ctx) {
  const status = ctx.state.status || {};
  const projects = [...(status.projects || [])].sort((a, b) => (a.name || "").localeCompare(b.name || ""));
  const key = projects.map((p) => (p.name || "") + ":" + Number(p.daily_budget_usd || 0)).join("|") + "|" + (status.update_available || "");

  el.__settingsCtx = ctx;
  // A stream frame arrives every few seconds. Rebuilding the fields each time
  // would eat what someone is typing, so the panel is only rebuilt when the
  // projects or their budgets really changed.
  if (el.__settingsKey === key && el.__settingsRoot && el.contains(el.__settingsRoot)) return;

  const drafts = el.__settingsDrafts || (el.__settingsDrafts = new Map());
  const root = h(
    "section",
    { class: "view settings", "aria-label": "Settings" },
    h("h1", { class: "view__title" }, "Settings"),
    h(
      "div",
      { class: "panel settings__panel" },
      h("h2", { class: "settings__title" }, "Daily budgets"),
      h(
        "p",
        { class: "settings__note muted" },
        "The most each project may spend in a day. A project that reaches its limit pauses until midnight UTC.",
      ),
      projects.length
        ? h("div", { class: "settings__rows" }, projects.map((project) => budgetRow(project, drafts, el)))
        : h("p", { class: "settings__empty muted" }, "No projects are registered yet. Start Atrui from a project folder and it appears here."),
    ),
    status.update_available
      ? h(
          "div",
          { class: "panel settings__panel" },
          h("h2", { class: "settings__title" }, "Update"),
          h(
            "p",
            { class: "settings__note muted" },
            `Atrui ${status.update_available} is available. Run atrui update in a terminal to install it.`,
          ),
        )
      : null,
  );

  el.__settingsKey = key;
  el.__settingsRoot = root;
  mount(el, root);
}
