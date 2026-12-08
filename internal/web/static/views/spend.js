// Spend and settings: today's money, the providers, the scorecard, and the
// daily budget each project may use.
//
// Both renders are pure views over ctx.state. The only change either makes is
// a budget Save, which goes through ctx.actions.

import { h, mount } from "../dom.js";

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

function fact(label, value) {
  return h(
    "span",
    { class: "spend-fact" },
    h("span", { class: "spend-fact__label" }, label),
    h("span", { class: "spend-fact__value num" }, value),
  );
}

function kpi(label, value, note) {
  return h(
    "div",
    { class: "spend-kpi" },
    h("p", { class: "spend-kpi__label" }, label),
    h("p", { class: "spend-kpi__value num" }, value),
    note ? h("p", { class: "spend-kpi__note muted" }, note) : null,
  );
}

// ---- the day's money -----------------------------------------------------

function hero(budget) {
  const spent = Number(budget.spent_today_usd || 0);
  const cap = Number(budget.daily_budget_usd || 0);
  const held = Number(budget.held_today_usd || 0);
  const ratio = cap > 0 ? Math.min(1, spent / cap) : 0;
  const over = cap > 0 && spent > cap;

  // The bar's width comes from the ratio, applied as a transform so a live
  // update never re-lays-out the row.
  const bar = h("div", {
    class: "spend__bar",
    role: "progressbar",
    "aria-label": "Spent today of the daily budget",
    "aria-valuemin": "0",
    "aria-valuemax": String(Math.max(cap, spent)),
    "aria-valuenow": String(Math.round(spent * 100) / 100),
  });
  const fill = h("span", { class: "spend__bar-fill" + (over ? " spend__bar-fill--over" : "") });
  fill.style.transform = "scaleX(" + ratio.toFixed(4) + ")";
  bar.append(fill);

  const facts = [];
  if (cap > 0) facts.push(fact("Left today", money(budget.remaining_today_usd)));
  if (Number(budget.burn_per_day_usd) > 0) facts.push(fact("Burn", money(budget.burn_per_day_usd) + " a day"));
  if (days(budget.days_left_at_burn)) facts.push(fact("Days left", days(budget.days_left_at_burn)));
  if (Number(budget.total_budget_usd) > 0) facts.push(fact("Left in total", money(budget.remaining_total_usd)));

  return h(
    "section",
    { class: "panel spend__hero", "aria-label": "Today's spending" },
    h(
      "p",
      { class: "spend__figure" },
      h("span", { class: "spend__figure-amount num" }, money(spent)),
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

function providerRow(provider) {
  const state = providerState(provider.state);
  const spent = Number(provider.spent_today_usd || 0);
  const held = Number(provider.held_today_usd || 0);
  const cap = Number(provider.daily_cap_usd || 0);
  return h(
    "li",
    { class: "spend-provider" },
    h(
      "div",
      { class: "spend-provider__head" },
      h("span", { class: "spend-provider__name" }, provider.name || "Provider"),
      h("span", { class: "pill" + (state.tone ? " " + state.tone : "") }, state.mark + " " + state.word),
      provider.detail ? h("span", { class: "spend-provider__detail muted" }, provider.detail) : null,
      Number(provider.active || 0) > 0
        ? h("span", { class: "spend-provider__active" }, h("span", { class: "num" }, Number(provider.active)), " working")
        : null,
    ),
    h(
      "div",
      { class: "spend-provider__money" },
      h("span", { class: "num" }, money(spent)),
      h(
        "span",
        { class: "spend-provider__cap muted" },
        cap > 0 ? [" of ", h("span", { class: "num" }, money(cap)), " today"] : " spent today",
      ),
      held > 0
        ? h(
            "span",
            { class: "spend-provider__held", title: "Set aside for runs still finishing; never added to what is spent" },
            h("span", { class: "pill" }, "◷"),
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
      ? h("ul", { class: "spend-providers" }, providers.map(providerRow))
      : h("p", { class: "spend-empty muted" }, "No providers are connected yet. Connect one from the terminal with atrui connect."),
  );
}

// ---- the scorecard -------------------------------------------------------

// projectSpend prefers the scorecard's own split, and falls back to each
// project's spent-today figure when there is no scorecard.
function projectSpend(kpis, projects) {
  const fromScorecard = kpis && kpis.spend_by_project ? Object.entries(kpis.spend_by_project) : [];
  const rows = fromScorecard.length
    ? fromScorecard
    : projects.filter((p) => Number(p.spent_today_usd) > 0).map((p) => [p.name || "Project", Number(p.spent_today_usd)]);
  return rows.filter(([, usd]) => Number(usd) > 0).sort((a, b) => Number(b[1]) - Number(a[1]));
}

function scorecardPanel(kpis, projects) {
  const body = [];
  if (!kpis) {
    body.push(h("p", { class: "spend-empty muted" }, "No scorecard yet. It appears once the daemon has recorded some work."));
  } else {
    const tiles = [];
    // A share or an average with no commits behind it is a made-up number, so
    // those are only shown once there is something to average.
    if (kpis.commits > 0) {
      tiles.push(kpi("First pass", pct(kpis.first_pass_pct), "merged on the first try"));
      if (kpis.has_cache_data) tiles.push(kpi("Cache hit", pct(kpis.cache_hit_pct), "prompt tokens from cache"));
      tiles.push(kpi("Cost per commit", money(kpis.cost_per_commit_usd), "last 24 hours"));
    }
    tiles.push(kpi("Merged", money(kpis.merged_usd), "behind a commit"));
    tiles.push(
      kpi(
        "Wasted",
        money(kpis.wasted_usd),
        Number(kpis.merged_usd) + Number(kpis.wasted_usd) > 0 ? pct(kpis.waste_pct) + " of spend" : "nothing wasted",
      ),
    );
    tiles.push(kpi("Held", money(kpis.held_usd), "set aside, not spent"));
    tiles.push(
      kpi(
        "Lines",
        [
          h("span", { class: "spend-plus" }, "+" + count(kpis.lines_added)),
          " ",
          h("span", { class: "spend-minus" }, "−" + count(kpis.lines_removed)),
        ],
        "added and removed",
      ),
    );
    body.push(h("div", { class: "spend-kpis" }, tiles));

    const byProject = projectSpend(kpis, projects);
    if (byProject.length) {
      body.push(h("h3", { class: "spend-section__subhead" }, "By project"));
      body.push(
        h(
          "div",
          { class: "spend-projects" },
          byProject.map(([name, usd]) =>
            h(
              "div",
              { class: "spend-project" },
              h("span", { class: "spend-project__name" }, name),
              h("span", { class: "spend-project__value num" }, money(usd)),
            ),
          ),
        ),
      );
    }
  }

  return h(
    "section",
    { class: "panel spend-section", "aria-label": "Scorecard" },
    h(
      "div",
      { class: "spend-section__head" },
      h("h2", { class: "spend-section__title" }, "Scorecard"),
      kpis
        ? h("span", { class: "spend-section__note" }, "last 24 hours · " + count(kpis.commits) + (kpis.commits === 1 ? " commit" : " commits"))
        : null,
    ),
    ...body,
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
        h("p", { class: "spend__sub muted" }, "Today's money, the providers, and the last 24 hours."),
      ),
      hero(budget),
      h("div", { class: "spend__grid" }, providersPanel(providers), scorecardPanel(kpis, status.projects || [])),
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
