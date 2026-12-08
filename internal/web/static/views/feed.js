// The live feed: what happened lately, one line per event, newest first.
//
// Two kinds of noise are folded away before drawing, the same way the
// terminal's timeline does it:
//
//   - a run of money-only lines becomes one line with the total, because a
//     row of "spent" lines buries the line that says what actually went wrong;
//   - the tries of one task become one line with a count ("· 4 tries"),
//     because a task that was built and retried four times is one story, not
//     five.
//
// Nothing here builds HTML from a string: every node comes from h(), so text
// from the daemon is always a text node.

import { arrive } from "../motion.js";
import { h, mount } from "../dom.js";

// The symbol and the word that carry a line's state. Colour repeats the
// meaning, it never holds it alone.
const KINDS = {
  plan: { glyph: "◈", word: "plan" },
  work: { glyph: "●", word: "work" },
  done: { glyph: "✓", word: "done" },
  problem: { glyph: "✗", word: "problem" },
  info: { glyph: "·", word: "note" },
};

// Which details blocks are unfolded, by row, so a live update does not close
// one while it is being read. Rows are rebuilt on every frame; this set is not.
const openDetails = new Set();
const openDetailsMax = 50;

// money is always two decimals with its sign.
function money(usd) {
  return "$" + Number(usd || 0).toFixed(2);
}

// plural is "1 run" or "3 runs".
function plural(n, word) {
  return n + " " + word + (n === 1 ? "" : "s");
}

// spentText is "$0.31 spent", or "under $0.01 spent" for a very small total.
function spentText(usd) {
  if (usd < 0.005) return "Under $0.01 spent";
  return money(usd) + " spent";
}

// ago is a short relative time; the exact time lives in the title. A clock
// that has not been synced is not worth "in -3m", so the future reads as now.
function ago(at) {
  const then = new Date(at).getTime();
  if (!Number.isFinite(then)) return "";
  const seconds = Math.max(0, Math.floor((Date.now() - then) / 1000));
  if (seconds < 45) return "just now";
  // Rounded, never 0: 45-59 seconds is a minute ago, not "0m".
  const minutes = Math.max(1, Math.round(seconds / 60));
  if (minutes < 60) return minutes + "m";
  const hours = Math.floor(minutes / 60);
  if (hours < 24) return hours + "h";
  return Math.floor(hours / 24) + "d";
}

// quotedTitle is the task name the daemon put in quotes in a line, if any.
// Every line about a task carries one: building it, failing it, merging it.
function quotedTitle(text) {
  const match = /[“"]([^”"]+)[”"]/.exec(text || "");
  return match ? match[1].trim() : "";
}

// isAttemptText says whether a line is part of a task's attempts: it starts
// building one, reports a failed try, or says the task now needs a person.
// A merge is deliberately not one: "Committed" is the end of the story and
// keeps its own row (and its change).
function isAttemptText(text) {
  return /^Building\b/.test(text) || /^Hit a snag\b/.test(text) || /\bneeds your help\b/.test(text);
}

// attemptKey names the task a line is about, so consecutive tries of it fold.
// The goal ("thread") is part of the name because two goals may have tasks
// with the same title.
function attemptKey(item) {
  const text = item.text || "";
  if (!isAttemptText(text)) return "";
  const title = quotedTitle(text);
  if (!title) return "";
  return (item.thread || "") + "\u0000" + title.toLowerCase();
}

// toRow is one ActivityView as the feed works with it. The daemon's snake_case
// fields become the row shape the view and its tests read.
function toRow(item) {
  return {
    kind: item.kind || "info",
    text: item.text || "",
    at: item.at || "",
    cost: Number(item.cost_usd) || 0,
    costOnly: !!item.cost_only,
    repeats: 0,
    detail: item.detail || "",
    commit: item.commit || "",
  };
}

// collapseAttempts folds the consecutive tries of one task into one row.
// A money line in between does not end the run: it is about those same tries,
// and the row keeps the newest line's words, time and detail. `repeats` counts
// the tries after the first, so five lines (one build, four retries) read
// "· 4 tries".
function collapseAttempts(activity) {
  const out = [];
  let open = null; // { key, row } while a task's tries may still fold
  for (const item of activity) {
    const key = attemptKey(item);
    if (item.cost_only) {
      // Kept in place, and the open run survives it.
      out.push(toRow(item));
      continue;
    }
    if (key && open && open.key === key) {
      open.row.repeats += 1;
      open.row.cost += Number(item.cost_usd) || 0;
      continue;
    }
    const row = toRow(item);
    out.push(row);
    open = key ? { key, row } : null;
  }
  return out;
}

// collapseCosts adds up runs of consecutive money-only rows into one row.
//
// A run of two or more becomes "the total spent on N runs". A single one is
// information, not noise, so it is left exactly as it was.
function collapseCosts(rows) {
  const out = [];
  for (let i = 0; i < rows.length; ) {
    if (!rows[i].costOnly) {
      out.push(rows[i]);
      i += 1;
      continue;
    }
    let total = 0;
    let runs = 0;
    let j = i;
    for (; j < rows.length && rows[j].costOnly; j += 1) {
      total += rows[j].cost;
      runs += 1;
    }
    if (runs === 1) {
      out.push(rows[i]);
      i = j;
      continue;
    }
    out.push({
      kind: "work",
      text: spentText(total) + " on " + plural(runs, "run"),
      at: rows[i].at,
      cost: total,
      costOnly: true,
      repeats: 0,
      detail: "",
      commit: "",
    });
    i = j;
  }
  return out;
}

// collapseActivity is the feed ready to draw: tries folded, then money folded.
export function collapseActivity(activity) {
  return collapseCosts(collapseAttempts(activity || []));
}

// rowKey identifies a row across renders, so an open Details stays open while
// the stream keeps replacing the list.
function rowKey(row) {
  return row.at + "\u0000" + row.text;
}

function rememberDetails(key, open) {
  if (!open) {
    openDetails.delete(key);
    return;
  }
  openDetails.add(key);
  if (openDetails.size > openDetailsMax) {
    openDetails.delete(openDetails.values().next().value);
  }
}

// timeNode is the short relative time, with the exact one in a title.
function timeNode(at) {
  const date = new Date(at);
  if (!at || Number.isNaN(date.getTime())) return null;
  return h(
    "time",
    { class: "feed__time", datetime: date.toISOString(), title: date.toLocaleString() },
    ago(at)
  );
}

// controls are what a row offers beyond its sentence: the raw text behind it,
// and the change it made.
function controlsFor(row, ctx) {
  const controls = [];
  if (row.detail) {
    const key = rowKey(row);
    const details = h(
      "details",
      { class: "feed__details", open: openDetails.has(key) },
      h("summary", { class: "feed__control" }, "Details"),
      h("pre", { class: "feed__detail" }, row.detail)
    );
    details.addEventListener("toggle", () => rememberDetails(key, details.open));
    controls.push(details);
  }
  if (row.commit && ctx.actions && ctx.actions.openInspector) {
    controls.push(
      h(
        "button",
        {
          type: "button",
          class: "feed__control",
          title: "Show the change this made (" + row.commit + ")",
          onclick: () => ctx.actions.openInspector({ kind: "diff", sha: row.commit }),
        },
        "View change"
      )
    );
  }
  return controls;
}

// rowNode is one line: the mark, the sentence with any count, what can be
// unfolded, and the time and cost pushed to the right edge.
function rowNode(row, ctx) {
  const kind = KINDS[row.kind] || KINDS.info;
  const time = timeNode(row.at);
  const cost = row.cost > 0 && !row.costOnly ? h("span", { class: "feed__cost num" }, money(row.cost)) : null;
  const controls = controlsFor(row, ctx);
  return h(
    "li",
    { class: "feed__row feed__row--" + (KINDS[row.kind] ? row.kind : "info") },
    h(
      "span",
      { class: "feed__mark" },
      h("span", { "aria-hidden": "true" }, kind.glyph),
      h("span", { class: "feed__kind" }, kind.word)
    ),
    h(
      "div",
      { class: "feed__body" },
      h(
        "p",
        { class: "feed__text" },
        row.text,
        row.repeats > 0
          ? h(
              "span",
              { class: "feed__repeats", title: "The same task tried " + plural(row.repeats, "more time") },
              " · " + row.repeats + (row.repeats === 1 ? " try" : " tries")
            )
          : null
      ),
      controls.length ? h("div", { class: "feed__controls" }, controls) : null
    ),
    h("div", { class: "feed__right num" }, time, cost)
  );
}

// showAll is set once a person asks for the whole feed; it lasts the visit.
let showAll = false;

// render draws the feed into el. The whole list is replaced on every frame;
// what a person unfolded is kept in openDetails, not in the DOM.
export function render(el, ctx) {
  const status = ctx.state.status;
  if (!status) {
    mount(el, h("p", { class: "feed__empty muted" }, "Waiting for the daemon…"));
    return;
  }
  const activity = status.activity || [];
  if (!activity.length) {
    mount(el, h("p", { class: "feed__empty muted" }, "Quiet for now."));
    return;
  }
  const all = collapseActivity(activity);
  // A page that shows the feed as one panel among others asks for only the
  // newest lines; the rest are one click away, never silently dropped.
  const limit = ctx.feedLimit && !showAll ? ctx.feedLimit : Infinity;
  const rows = all.slice(0, limit).map((row) => ({ key: rowKey(row), el: rowNode(row, ctx) }));
  const more =
    all.length > limit
      ? h(
          "button",
          {
            type: "button",
            class: "btn feed__more",
            onclick: () => {
              showAll = true;
              render(el, ctx);
            },
          },
          `Show all ${all.length}`
        )
      : null;
  mount(
    el,
    h(
      "section",
      { class: "feed", "aria-label": "Recent activity, newest first" },
      h(
        "ol",
        { class: "feed__rows" },
        rows.map((row) => row.el)
      ),
      more
    )
  );
  // A line that was not there a moment ago eases in; the rest stay still.
  arrive("feed", rows);
}
