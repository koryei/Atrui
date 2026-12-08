// The pieces the overview and the spend page share: the panel of four key
// numbers and the dot-matrix chart of the last day, hour by hour.
//
// Both only draw what the daemon sent. A figure with nothing behind it shows
// a dash and says why, rather than a made-up zero.

import { h } from "../dom.js";
import { icon } from "../icons.js";
import { roll } from "../motion.js";

export function money(usd) {
  return "$" + Number(usd || 0).toFixed(2);
}

export function count(n) {
  return Number(n || 0).toLocaleString();
}

// ---- the arrows ------------------------------------------------------------

// hoursOf is the scorecard's 24 clock hours, oldest first, or [].
export function hoursOf(kpis) {
  return kpis && Array.isArray(kpis.hours) ? kpis.hours : [];
}

// halves sums the hours into the last 12 and the 12 before them, which is
// what every arrow compares. Without hours there is no arrow.
export function halves(kpis) {
  const hours = hoursOf(kpis);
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

// delta is which way a figure moved between the two halves of the day, and
// whether that way is good. better is "up" for commits, "down" for failures
// and cost.
export function delta(before, after, better) {
  if (!(before > 0) && !(after > 0)) return null;
  if (!(before > 0)) return { dir: "up", text: "new", good: better === "up" };
  const change = Math.round(((after - before) / before) * 100);
  if (change === 0) return { dir: "flat", text: "0%", good: true };
  const dir = change > 0 ? "up" : "down";
  return { dir, text: Math.abs(change) + "%", good: dir === better };
}

// ---- the four key numbers ------------------------------------------------------

// kpiTile is one number: an icon chip and its name, the figure in the pixel
// face, one line saying what it means, and the arrow when there is one.
// tone colours the chip only; the words carry the meaning.
export function kpiTile({ name, iconName, tone, value, note, change }) {
  const arrow = change
    ? h(
        "span",
        { class: `kpi__delta kpi__delta--${change.good ? "good" : "bad"}`, title: "Last 12 hours against the 12 before" },
        h("span", { "aria-hidden": "true" }, change.dir === "up" ? "↑" : change.dir === "down" ? "↓" : "→"),
        h("span", { class: "sr-only" }, change.dir === "up" ? "up " : change.dir === "down" ? "down " : "no change "),
        h("span", { class: "num" }, change.text),
      )
    : null;
  return h(
    "div",
    { class: "kpi" },
    h(
      "p",
      { class: "kpi__head" },
      h("span", { class: `kpi__chip kpi__chip--${tone}`, "aria-hidden": "true" }, icon(iconName, 15)),
      name,
    ),
    h("p", { class: "kpi__value num" }, roll(value, "kpi-" + name)),
    h("p", { class: "kpi__foot" }, h("span", { class: "kpi__note" }, note), arrow),
  );
}

export function kpiPanel(label, tiles) {
  return h("section", { class: "panel kpis", "aria-label": label }, tiles.map(kpiTile));
}

// ---- the dot-matrix chart ---------------------------------------------------------

// ROWS is how many dots tall a chart is, and SUB how many dot columns each
// hour gets. Between two hours the height is drawn on a straight line from
// one to the next, so the lit dots read as an area under a curve rather than
// a row of separate bars.
const ROWS = 16;
const SUB = 3;

// A 4x4 ordered-dither threshold (Bayer). Used to thin the dots out as they go
// deeper under the line, so the area reads as a fading texture instead of a
// solid block.
const BAYER = [
  [0, 8, 2, 10],
  [12, 4, 14, 6],
  [3, 11, 1, 9],
  [15, 7, 13, 5],
];

// dithered says whether the dot at this depth under the column's top is drawn.
// The top row always is; the chance falls off with depth through the Bayer
// threshold, which is what gives the ragged, printed look.
function dithered(depth, height, row, col) {
  if (height <= 2) return true;
  const ratio = depth / (height - 1);
  return (1 - ratio) * 16 > BAYER[row % 4][col % 4];
}

// hourLabel is a clock hour in the viewer's own time, "14:00".
export function hourLabel(start) {
  const at = new Date(start);
  return Number.isNaN(at.getTime()) ? "" : String(at.getHours()).padStart(2, "0") + ":00";
}

// dotChart draws one figure of the last 24 hours as a field of dots, one
// column per hour, lit up to the hour's share of the busiest one, with an
// outline over the lit tops. tone is kept as a name for what the chart shows
// ("ok" or "warn"); both draw in the one accent.
//
//   title     the panel's name
//   figure    the big number under it (text)
//   aside     a short line on the right of the figure, or null
//   valueOf   hour -> number
//   format    number -> scale label
//   describe  hour -> what pointing at a column says
//   summary   what a screen reader hears for the whole chart
export function dotChart({ title, figure, aside, hours, valueOf, format, tone, describe, summary }) {
  const values = hours.map((x) => Math.max(0, Number(valueOf(x)) || 0));
  const top = Math.max(0, ...values);
  const cols = Math.max(1, (hours.length - 1) * SUB + 1);
  // at is the height at a dot column, on the line between its two hours.
  const at = (j) => {
    if (hours.length === 1) return values[0];
    const x = j / SUB;
    const i = Math.min(hours.length - 2, Math.floor(x));
    return values[i] + (values[i + 1] - values[i]) * (x - i);
  };
  const lit = Array.from({ length: cols }, (_, j) => {
    const v = at(j);
    return top > 0 && v > 0 ? Math.max(1, Math.round((v / top) * ROWS)) : 0;
  });

  const field = h("div", { class: "dots", style: `--cols:${cols}` });
  for (let j = 0; j < cols; j++) {
    const hour = hours[Math.min(hours.length - 1, Math.round(j / SUB))];
    const col = h("span", { class: "dots__col", title: describe(hour) });
    for (let r = 0; r < ROWS; r++) {
      const on = r < lit[j] && dithered(lit[j] - 1 - r, lit[j], r, j);
      col.appendChild(h("span", { class: on ? `dots__dot dots__dot--${tone}` : "dots__dot" }));
    }
    field.appendChild(col);
  }

  // The outline runs through the top of each lit column, in the same 0..100
  // box the field fills, so it sits on the dots at any width.
  const NS = "http://www.w3.org/2000/svg";
  const line = document.createElementNS(NS, "svg");
  line.setAttribute("class", `dots__line dots__line--${tone}`);
  line.setAttribute("viewBox", "0 0 100 100");
  line.setAttribute("preserveAspectRatio", "none");
  line.setAttribute("aria-hidden", "true");
  const path = document.createElementNS(NS, "polyline");
  path.setAttribute("points", lit.map((n, j) => `${((j + 0.5) / cols) * 100},${100 - (n / ROWS) * 100}`).join(" "));
  path.setAttribute("pathLength", "1");
  line.appendChild(path);

  return h(
    "section",
    { class: "panel chart", "aria-label": title },
    h("h2", { class: "panel__title" }, title),
    h(
      "div",
      { class: "chart__figure" },
      h("p", { class: "chart__value num" }, roll(figure, "chart-" + title)),
      aside ? h("p", { class: "chart__aside" }, aside) : null,
    ),
    h(
      "div",
      { class: "chart__body" },
      h(
        "div",
        { class: "chart__scale num", "aria-hidden": "true" },
        h("span", null, format(top)),
        h("span", null, format(top / 2)),
        h("span", null, format(0)),
      ),
      h("div", { class: "chart__plot", role: "img", "aria-label": summary }, field, line),
    ),
    h(
      "div",
      { class: "chart__axis num", "aria-hidden": "true" },
      h("span", null, hours.length ? hourLabel(hours[0].start) : ""),
      h("span", null, hours.length ? hourLabel(hours[Math.floor(hours.length / 2)].start) : ""),
      h("span", null, "now"),
    ),
  );
}

// spendChart and commitsChart are the two charts of the last day, so the
// overview and the spend page draw them the same way.
export function spendChart(kpis) {
  const hours = hoursOf(kpis);
  if (!hours.length) return null;
  const total = hours.reduce((acc, x) => acc + Number(x.spent_usd || 0), 0);
  const split = halves(kpis);
  const change = split && delta(split.before.spent, split.after.spent, "down");
  return dotChart({
    title: "Spending by hour",
    figure: money(total),
    aside: change ? `${change.dir === "up" ? "↑" : change.dir === "down" ? "↓" : "→"} ${change.text} against the 12 hours before` : "last 24 hours",
    hours,
    valueOf: (x) => x.spent_usd,
    format: (v) => (v >= 10 ? "$" + Math.round(v) : "$" + v.toFixed(2)),
    tone: "warn",
    describe: (x) => `${hourLabel(x.start)}: ${money(x.spent_usd)} spent`,
    summary: total > 0 ? `${money(total)} spent over the last 24 hours.` : "Nothing was spent in the last 24 hours.",
  });
}

export function commitsChart(kpis) {
  const hours = hoursOf(kpis);
  if (!hours.length) return null;
  const total = hours.reduce((acc, x) => acc + Number(x.commits || 0), 0);
  const failed = hours.reduce((acc, x) => acc + Number(x.failed || 0), 0);
  return dotChart({
    title: "Commits by hour",
    figure: count(total),
    aside: `${count(failed)} ${failed === 1 ? "try" : "tries"} failed the tests`,
    hours,
    valueOf: (x) => x.commits,
    format: (v) => String(Math.round(v)),
    tone: "ok",
    describe: (x) => `${hourLabel(x.start)}: ${x.commits || 0} commits, ${x.failed || 0} failed`,
    summary: total > 0 ? `${total} commits over the last 24 hours, ${failed} failed tries.` : "No commits in the last 24 hours.",
  });
}
