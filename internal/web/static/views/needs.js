// The needs-you card.
//
// This is the one block on the screen that cannot move without a person, so it
// fails safely: the card keeps a fixed maximum height, the long reason is what
// gives way, and the three answers stay pinned to the bottom where a thumb can
// reach them on a 320px phone.
import { h, mount } from "../dom.js";
import { choiceRow } from "./choices.js";

// The three answers, left to right. They are chosen with the arrow keys and
// sent with Enter (see choices.js); there are no number keys.
const CHOICES = [
  ["retry", "Retry"],
  ["skip", "Skip"],
  ["cancel", "Cancel"],
];

// Reasons a person chose to read in full. The whole view is rebuilt on every
// stream frame, so the open state has to live outside the nodes it belongs to;
// a disclosure that closes itself a second after it opens is useless.
const openReasons = new Set();

// newestNeeding is the most recent goal waiting on a person. Threads arrive
// newest first; the created time is compared as well so the card stays right
// even if that order ever changes. It is exported because the announcer in
// app.js must speak about the same goal this card shows.
export function newestNeeding(threads) {
  let pick = null;
  for (const thread of threads) {
    if (!thread || !thread.needs_you) continue;
    if (!pick) {
      pick = thread;
      continue;
    }
    const next = Date.parse(thread.created || "");
    const held = Date.parse(pick.created || "");
    if (Number.isFinite(next) && Number.isFinite(held) && next > held) pick = thread;
  }
  return pick;
}

// answering holds the goal ids whose answer is on its way. It lives outside
// the DOM because a stream frame rebuilds the card, and a rebuilt card with
// live buttons would let the same answer be sent twice.
const answering = new Set();

// runAction disables its buttons while one request is in flight, then puts
// them back. A failure is left to the app's toast; the card stays so another
// choice can be tried.
async function runAction(ctx, card, buttons, call) {
  const action = call.action;
  if (typeof action !== "function") return;
  const key = call.args && call.args.length ? String(call.args[0]) : "";
  if (answering.has(key)) return;
  answering.add(key);
  card.setAttribute("aria-busy", "true");
  for (const button of buttons) button.disabled = true;
  try {
    await action(...call.args);
  } catch {
    // Reported by the action layer, not here.
  } finally {
    answering.delete(key);
    card.removeAttribute("aria-busy");
    for (const button of buttons) if (button.isConnected) button.disabled = false;
  }
}

function checksBlock(thread) {
  const checks = Array.isArray(thread.checks) ? thread.checks : [];
  if (checks.length === 0) return null;
  return h(
    "div",
    { class: "needs__checks" },
    h("p", { class: "needs__label" }, "Only you can check:"),
    h(
      "ul",
      { class: "needs__checklist" },
      checks.map((check) => h("li", {}, check)),
    ),
  );
}

// reasonBlock is the clamped reason plus its disclosure. Opening it does not
// grow the card: the middle stretch scrolls, the answers stay put.
function reasonBlock(thread, repaint) {
  const open = openReasons.has(thread.id);
  const reason = h(
    "p",
    { class: open ? "needs__reason needs__reason--open" : "needs__reason" },
    thread.needs_you,
  );
  const toggle = h(
    "button",
    {
      class: "needs__read",
      type: "button",
      "aria-expanded": open ? "true" : "false",
      onclick: () => {
        if (openReasons.has(thread.id)) openReasons.delete(thread.id);
        else openReasons.add(thread.id);
        const next = repaint();
        if (next) next.focus();
      },
    },
    open ? "Show less" : "Read the whole reason",
  );
  return [reason, toggle];
}

function needsCard(el, ctx, thread) {
  const card = h("section", {
    class: "needs__card",
    role: "region",
    "aria-label": "Needs you: " + (thread.title || "a goal"),
  });
  const buttons = [];
  let press = () => {};

  const answers = CHOICES.map(([choice, label]) => {
    const button = h(
      "button",
      {
        class: choice === "retry" ? "btn btn--primary needs__choice" : choice === "cancel" ? "btn btn--danger needs__choice" : "btn needs__choice",
        type: "button",
        // A stable name for this answer, so a repaint can put the keyboard
        // back on it (the node itself is replaced).
        "data-need-choice": choice,
        onclick: () => press(choice),
      },
      h("span", { class: "choice__label" }, label),
    );
    // An answer already on its way keeps its buttons shut across a repaint.
    if (answering.has(thread.id)) button.disabled = true;
    buttons.push(button);
    return { name: choice, button };
  });
  const choices = choiceRow("needs:" + thread.id, "Answer", answers, "needs__choices");

  press = (choice) => runAction(ctx, card, buttons, { action: ctx.actions && ctx.actions.answer, args: [thread.id, choice] });

  // Two parts: the words (title, checks, reason) and the answers. A wide card
  // sets them side by side, a narrow one stacks them.
  mount(
    card,
    h(
      "div",
      { class: "needs__body" },
      h("h2", { class: "needs__title" }, thread.title || "A goal needs you"),
      h(
        "div",
        { class: "needs__middle" },
      checksBlock(thread),
      reasonBlock(thread, () => {
          paint(el, ctx);
          return el.querySelector(".needs__read");
        }),
      ),
    ),
    h(
      "div",
      { class: "needs__foot" },
      choices,
      h(
        "p",
        { class: "needs__hint dim" },
        h(
          "span",
          { class: "needs__keys" },
          h("kbd", { class: "key" }, "←"),
          h("kbd", { class: "key" }, "→"),
          " choose · ",
          h("kbd", { class: "key" }, "Enter"),
          " answer · ",
        ),
        "or type below",
      ),
    ),
  );

  return card;
}

function recoveryCard(ctx, recovery) {
  const card = h("section", {
    class: "needs__card needs__card--recovery",
    role: "region",
    "aria-label": "A goal could not start",
  });
  const buttons = [];
  const run = (choice) => runAction(ctx, card, buttons, { action: ctx.actions && ctx.actions.recover, args: [recovery.goal, choice] });

  const answers = [];
  const fix = h(
    "button",
    { class: "btn btn--primary", type: "button", "data-need-choice": "fix", onclick: () => run("fix") },
    h("span", { class: "choice__label" }, "Fix the failing tests first"),
  );
  buttons.push(fix);
  answers.push({ name: "fix", button: fix });

  if (recovery.build_cmd) {
    const build = h(
      "button",
      { class: "btn", type: "button", title: "Run: " + recovery.build_cmd, "data-need-choice": "build", onclick: () => run("build") },
      h("span", { class: "choice__label" }, "Use the build check"),
    );
    buttons.push(build);
    answers.push({ name: "build", button: build });
  }

  mount(
    card,
    h(
      "div",
      { class: "needs__body" },
      h("h2", { class: "needs__title" }, "A goal could not start" + (recovery.project ? " in " + recovery.project : "")),
      h("p", { class: "needs__reason needs__reason--plain" }, recovery.message || "The project's own tests already fail."),
      recovery.detail
        ? h(
            "details",
            { class: "needs__details" },
            h("summary", { class: "needs__summary" }, "Details"),
            h("pre", { class: "needs__detail" }, recovery.detail),
          )
        : null,
    ),
    h("div", { class: "needs__foot" }, choiceRow("recovery:" + (recovery.goal || ""), "How to start", answers, "needs__choices needs__choices--recovery")),
  );
  return card;
}

// focusedControl names the card control that had the keyboard, if any. The
// card is rebuilt on every stream frame, so without remembering this a person
// tabbing to an answer would lose their place a few seconds later.
function focusedControl(el) {
  const node = document.activeElement;
  if (!node || node === el || !el.contains(node)) return null;
  if (node.dataset && node.dataset.needChoice) return { choice: node.dataset.needChoice };
  if (node.classList && node.classList.contains("needs__read")) return { read: true };
  return null;
}

// restoreFocus puts the keyboard back on the same answer after a repaint.
function restoreFocus(el, refocus) {
  const target = refocus.read
    ? el.querySelector(".needs__read")
    : el.querySelector(`[data-need-choice="${refocus.choice}"]`);
  if (target) target.focus();
}

function paint(el, ctx) {
  const status = (ctx.state && ctx.state.status) || {};
  const thread = newestNeeding(status.threads || []);
  const refocus = focusedControl(el);
  const cards = [];
  if (thread) cards.push(needsCard(el, ctx, thread));
  if (status.recovery) cards.push(recoveryCard(ctx, status.recovery));

  if (cards.length === 0) {
    mount(el);
    return;
  }
  mount(el, h("div", { class: "needs" }, cards));
  if (refocus) restoreFocus(el, refocus);
}

// render is the whole view: the newest goal waiting on a person, then the two
// ways out when a goal could not start at all.
export function render(el, ctx) {
  paint(el, ctx);
}
