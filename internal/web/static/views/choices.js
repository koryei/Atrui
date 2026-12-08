// A row of answers that works like a terminal menu: one answer is always
// highlighted, the left and right arrows move the highlight, and Enter (or a
// tap) sends the highlighted one. No number keys: a digit typed by accident
// must never retry, skip or cancel a goal.
//
// The row is a roving-tabindex group (the WAI-ARIA toolbar pattern): Tab
// reaches the highlighted answer once, the arrows move inside the row, and
// Enter and Space are the buttons' own, so a key press and a click take the
// same path, including a disabled answer.
//
// The cards are rebuilt on every stream frame, so the highlight is kept here
// by the row's name rather than on the nodes.

import { h } from "../dom.js";

const highlighted = new Map(); // row name -> answer name

// The rows built so far, in paint order (the needs-you card before the
// recovery card), for the page-level arrow keys. A row is replaced when its
// card is rebuilt; ones no longer on the page are skipped when looked up.
let rows = [];

// choiceRow builds the row. answers is [{ name, button }]; the buttons are
// already wired. label is what a screen reader hears for the group.
export function choiceRow(rowName, label, answers, extraClass = "") {
  const names = answers.map((a) => a.name);
  let current = highlighted.get(rowName);
  if (!names.includes(current)) current = names[0];
  highlighted.set(rowName, current);

  const row = h("div", {
    class: "choices" + (extraClass ? " " + extraClass : ""),
    role: "toolbar",
    "aria-label": label,
  });

  const mark = (name, focus) => {
    highlighted.set(rowName, name);
    for (const a of answers) {
      const on = a.name === name;
      a.button.tabIndex = on ? 0 : -1;
      a.button.classList.toggle("choice--on", on);
    }
    if (focus) {
      const target = answers.find((a) => a.name === name);
      if (target) target.button.focus();
    }
  };

  for (const a of answers) {
    a.button.classList.add("choice");
    // The Enter key cap shows on the highlighted answer only; it sits inside
    // the button, so it is part of what is tapped.
    a.button.appendChild(h("kbd", { class: "choice__enter", "aria-hidden": "true" }, "↵"));
    // A pointer or Tab that lands on an answer moves the highlight with it.
    a.button.addEventListener("focus", () => mark(a.name, false));
    row.appendChild(a.button);
  }
  mark(current, false);

  row.addEventListener("keydown", (event) => {
    if (event.metaKey || event.ctrlKey || event.altKey) return;
    const at = names.indexOf(highlighted.get(rowName));
    let next = -1;
    if (event.key === "ArrowRight" || event.key === "ArrowDown") next = (at + 1) % names.length;
    else if (event.key === "ArrowLeft" || event.key === "ArrowUp") next = (at - 1 + names.length) % names.length;
    else if (event.key === "Home") next = 0;
    else if (event.key === "End") next = names.length - 1;
    if (next < 0) return;
    event.preventDefault();
    // Arrow keys must not leak to the goal list's own ↑ ↓ handling.
    event.stopPropagation();
    mark(names[next], true);
  });

  rows = rows.filter((r) => r.name !== rowName);
  rows.push({ name: rowName, row, answers });
  return row;
}

// With nothing focused, an arrow key reaches the newest card's answers: the
// first press only puts the keyboard on the highlighted answer (nothing is
// sent), so the person sees where they are before Enter does anything.
document.addEventListener("keydown", (event) => {
  if (event.defaultPrevented || event.metaKey || event.ctrlKey || event.altKey) return;
  if (event.key !== "ArrowLeft" && event.key !== "ArrowRight") return;
  const focus = document.activeElement;
  if (focus && focus !== document.body) return;
  const live = rows.find((r) => r.row.isConnected && r.row.getClientRects().length > 0);
  if (!live) return;
  const target = live.row.querySelector(".choice--on");
  if (!target || target.disabled) return;
  event.preventDefault();
  target.focus();
});
