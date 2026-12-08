// The goals rail: one row per goal with its state, title and progress line,
// and the tasks of the goal that is open.
//
// A goal is a disclosure button: clicking it (Enter and Space already work on
// a button) opens its tasks, and clicking it again closes them. Arrow Up and
// Arrow Down move the selection. A re-render replaces the list, so the row
// that had the keyboard is focused again afterwards.
//
// The view only reads the daemon's picture (ctx.state) and asks the shell to
// change things through ctx.actions; it never touches the state itself.

import { h, mount } from "../dom.js";
import { visibleThreads } from "../store.js";

// The daemon's words for a goal's state, with the symbol that carries them.
// Planning and working share the filled circle; the word and the colour tell
// them apart.
// tone is the pill colour, so a state reads as a chip like the other statuses.
const GOAL_STATES = {
  planning: { glyph: "●", word: "planning", tone: "warn" },
  working: { glyph: "●", word: "working", tone: "warn" },
  done: { glyph: "✓", word: "done", tone: "ok" },
  "needs you": { glyph: "✗", word: "needs you", tone: "bad" },
};

// A task's state. Waiting is hollow so it reads as "not started" beside the
// filled circle of a task that is working.
const TASK_STATES = {
  waiting: { glyph: "○", word: "waiting" },
  working: { glyph: "●", word: "working" },
  done: { glyph: "✓", word: "done" },
  stuck: { glyph: "✗", word: "stuck" },
};

// slug turns a state into a class name ("needs you" -> "needs-you").
function slug(state) {
  return (
    String(state || "unknown")
      .toLowerCase()
      .trim()
      .replace(/[^a-z0-9]+/g, "-")
      .replace(/^-|-$/g, "") || "unknown"
  );
}

// safeId turns a goal id into something usable inside an element id.
function safeId(id) {
  return String(id || "goal").replace(/[^A-Za-z0-9_-]+/g, "-");
}

function goalState(goal) {
  return GOAL_STATES[goal.state] || { glyph: "●", word: goal.state || "unknown" };
}

function taskState(task) {
  return TASK_STATES[task.state] || { glyph: "●", word: task.state || "unknown" };
}

// progressLine is the daemon's own sentence when it has one. Goals from
// before waves have none, so a count of their tasks stands in.
function progressLine(goal) {
  if (goal.progress) return goal.progress;
  const tasks = goal.tasks || [];
  if (!tasks.length) return "";
  const counts = { done: 0, working: 0, stuck: 0, waiting: 0 };
  for (const task of tasks) counts[task.state] = (counts[task.state] || 0) + 1;
  const parts = [];
  if (goal.wave) parts.push("Wave " + goal.wave);
  parts.push(`${counts.done} of ${tasks.length} ${tasks.length === 1 ? "task" : "tasks"} done`);
  if (counts.working) parts.push(`${counts.working} working`);
  if (counts.stuck) parts.push(`${counts.stuck} stuck`);
  return parts.join(" · ");
}

// taskBar is one segment per task, coloured by its state, so a goal's
// progress can be read at a glance down the whole rail. The words beside it
// (the progress line) carry the same facts for anyone who cannot see colour.
function taskBar(goal) {
  const tasks = goal.tasks || [];
  if (!tasks.length) return null;
  return h(
    "span",
    { class: "goal__bar", "aria-hidden": "true" },
    tasks.slice(0, 24).map((task) => h("span", { class: `goal__seg goal__seg--${slug(task.state)}` })),
  );
}

// taskList is what an open goal shows: every task with its state, and the
// note of a task that is stuck.
function taskList(goal) {
  const tasks = goal.tasks || [];
  if (!tasks.length) {
    return h("p", { class: "goal__tasks-empty muted" }, "No tasks yet.");
  }
  return h(
    "ol",
    { class: "goal__task-list" },
    tasks.map((task) => {
      const state = taskState(task);
      return h(
        "li",
        { class: `task task--${slug(task.state)}` },
        h(
          "div",
          { class: "task__row" },
          h(
            "span",
            { class: `task__state task__state--${slug(task.state)}` },
            h("span", { "aria-hidden": "true" }, state.glyph),
            " " + state.word
          ),
          h("span", { class: "task__title" }, task.title || task.id)
        ),
        task.note ? h("p", { class: "task__note" }, task.note) : null
      );
    })
  );
}

// ---- the controls under an open goal -------------------------------------

// The two one-tap controls. One tap only arms one: the second tap, within
// five seconds, is the one that changes the goal's commits. Both the colour
// and the label say which state a button is in.
const ARM_MS = 5000;

const ACTION_LABELS = {
  ship: {
    idle: "Ship to main",
    armed: "Tap again to send this goal's commits to main",
    busy: "Shipping…",
  },
  rollback: {
    idle: "Roll back",
    armed: "Tap again to undo every change of this goal",
    busy: "Rolling back…",
  },
};

// Armed and running live outside the DOM because a stream frame rebuilds the
// rail: an armed button that forgot it was armed a second later would make the
// second tap start over, and a running one would be tappable again.
const armed = { goal: "", action: "", until: 0, timer: null };
const running = new Set();

function actionKey(goalId, action) {
  return goalId + "\u0000" + action;
}

// actionId is stable across re-renders, so a timer or a finished request can
// find the button that is on screen now.
function actionId(goalId, action) {
  return `goal-${action}-${safeId(goalId)}`;
}

function isArmed(goalId, action) {
  return armed.goal === goalId && armed.action === action && Date.now() < armed.until;
}

function isRunning(goalId, action) {
  return running.has(actionKey(goalId, action));
}

// paintAction writes the state into one button: the label first, because the
// words have to carry the state on their own, then the colour.
function paintAction(button, goalId, action) {
  if (!button) return;
  const labels = ACTION_LABELS[action];
  const working = isRunning(goalId, action);
  const arming = !working && isArmed(goalId, action);
  button.disabled = working;
  button.textContent = working ? labels.busy : arming ? labels.armed : labels.idle;
  button.classList.toggle("goal__action--armed", arming);
  button.classList.toggle("goal__action--busy", working);
  if (working) button.setAttribute("aria-busy", "true");
  else button.removeAttribute("aria-busy");
  if (arming) button.setAttribute("aria-pressed", "true");
  else button.removeAttribute("aria-pressed");
}

// disarm forgets the armed button and stops its timer, and says which one it
// was so the caller can put that button back.
function disarm() {
  if (armed.timer !== null) clearTimeout(armed.timer);
  const last = { goal: armed.goal, action: armed.action };
  armed.goal = "";
  armed.action = "";
  armed.until = 0;
  armed.timer = null;
  return last;
}

function arm(goalId, action) {
  const last = disarm();
  if (last.goal) {
    paintAction(document.getElementById(actionId(last.goal, last.action)), last.goal, last.action);
  }
  armed.goal = goalId;
  armed.action = action;
  armed.until = Date.now() + ARM_MS;
  armed.timer = setTimeout(() => {
    const last = disarm();
    paintAction(document.getElementById(actionId(last.goal, last.action)), last.goal, last.action);
  }, ARM_MS);
  paintAction(document.getElementById(actionId(goalId, action)), goalId, action);
}

async function runAction(ctx, goal, action) {
  const call = ctx.actions && ctx.actions[action];
  if (typeof call !== "function") return;
  running.add(actionKey(goal.id, action));
  paintAction(document.getElementById(actionId(goal.id, action)), goal.id, action);
  try {
    await call(goal.id);
  } catch {
    // The shell reports a failure as a toast; the button just goes back.
  } finally {
    running.delete(actionKey(goal.id, action));
    paintAction(document.getElementById(actionId(goal.id, action)), goal.id, action);
  }
}

// pressAction is the whole two-tap rule: the first tap arms, the second (while
// still armed) acts. A tap after the five seconds start over.
function pressAction(ctx, goal, action) {
  if (isRunning(goal.id, action)) return;
  if (isArmed(goal.id, action)) {
    disarm();
    paintAction(document.getElementById(actionId(goal.id, action)), goal.id, action);
    runAction(ctx, goal, action);
    return;
  }
  arm(goal.id, action);
}

function actionButton(ctx, goal, action) {
  const button = h(
    "button",
    {
      type: "button",
      id: actionId(goal.id, action),
      class: `btn goal__action goal__action--${action}`,
      "data-goal": goal.id,
      "data-action": action,
      onclick: () => pressAction(ctx, goal, action),
    },
    ACTION_LABELS[action].idle
  );
  paintAction(button, goal.id, action);
  return button;
}

function goalLink(goal, href, label, title) {
  const target = String(href || "").trim();
  if (!target) return null;
  let url;
  try {
    url = new URL(target, document.baseURI);
  } catch {
    return null;
  }
  // A project's settings must never turn into a javascript: link that runs
  // with the dashboard's rights.
  if (url.protocol !== "http:" && url.protocol !== "https:") return null;
  return h(
    "a",
    {
      // A stable id and goal, so a stream frame can put the keyboard back on
      // this link rather than on the goal's button.
      id: `goal-link-${safeId(goal.id)}-${safeId(label)}`,
      class: "goal__link",
      "data-goal": goal.id,
      href: url.href,
      title,
      target: "_blank",
      rel: "noopener noreferrer",
    },
    label
  );
}

// goalActions is what an open goal offers besides its tasks: the two one-tap
// controls when the daemon allows them, the links to the shipped change and the
// preview, and the replay of the build.
function goalActions(ctx, goal) {
  const controls = [];
  if (goal.can_ship) controls.push(actionButton(ctx, goal, "ship"));
  if (goal.can_rollback) controls.push(actionButton(ctx, goal, "rollback"));
  if (goal.ship_url) {
    controls.push(goalLink(goal, goal.ship_url, "Pull request", "Open the pull request in a new tab"));
  }
  if (goal.preview_url) {
    controls.push(goalLink(goal, goal.preview_url, "Try it", "Open the finished work in a new tab"));
  }
  if ((goal.frames || 0) > 0) {
    controls.push(
      h(
        "button",
        {
          type: "button",
          id: actionId(goal.id, "replay"),
          class: "btn goal__action goal__action--replay",
          "data-goal": goal.id,
          "data-action": "replay",
          onclick: () => ctx.actions.openInspector({ kind: "replay", goal: goal.id }),
        },
        "Replay build"
      )
    );
  }
  const shown = controls.filter(Boolean);
  if (!shown.length) return null;
  return h("div", { class: "goal__actions" }, shown);
}

// goalRow is one goal and, when it is open, its tasks. The tasks stay in the
// DOM only while the goal is open, so a stuck task's note is never shown (or
// read out) behind a closed row.
function goalRow(ctx, goal, expanded) {
  const state = goalState(goal);
  const progress = progressLine(goal);
  const tasksId = `goal-tasks-${safeId(goal.id)}`;
  return h(
    "li",
    { class: "goal" },
    h(
      "button",
      {
        type: "button",
        class: "goal__button" + (expanded ? " goal__button--selected" : ""),
        "aria-expanded": expanded ? "true" : "false",
        "aria-controls": tasksId,
        "data-goal": goal.id,
        onclick: () => ctx.actions.selectGoal(expanded ? "" : goal.id),
      },
      h(
        "span",
        { class: "goal__top" },
        h(
          "span",
          { class: `goal__state pill pill--${state.tone || "warn"} goal__state--${slug(goal.state)}` },
          h("span", { "aria-hidden": "true" }, state.glyph),
          " " + state.word
        )
      ),
      h("span", { class: "goal__title" }, goal.title || goal.id),
      taskBar(goal),
      progress ? h("span", { class: "goal__progress", title: progress }, progress) : null
    ),
    h(
      "div",
      { class: "goal__tasks", id: tasksId, hidden: !expanded },
      expanded ? [taskList(goal), goalActions(ctx, goal)] : null
    )
  );
}

// countProjects says whether grouping would mean anything.
function countProjects(threads) {
  const names = new Set();
  for (const thread of threads) names.add(thread.project || "");
  return names.size;
}

// byProject keeps the order the goals arrived in and groups them by project.
function byProject(threads) {
  const order = [];
  const groups = new Map();
  for (const thread of threads) {
    const name = thread.project || "";
    if (!groups.has(name)) {
      groups.set(name, []);
      order.push(name);
    }
    groups.get(name).push(thread);
  }
  return order.map((project) => ({ project, threads: groups.get(project) }));
}

function emptyLine(ctx) {
  if (!ctx.state.status) return "Waiting for the daemon…";
  if (ctx.state.selectedProject) return "No goals in this project yet.";
  return "No goals yet. Type what you want built below.";
}

// isTextField says whether the keyboard belongs to something a person is
// typing in. The rail has no field today, but a control added later must not
// lose its arrow keys (moving the caret, choosing in a select) to this list.
function isTextField(node) {
  if (!node) return false;
  const tag = node.tagName;
  if (tag === "INPUT" || tag === "TEXTAREA" || tag === "SELECT") return true;
  return !!node.isContentEditable;
}

// onKeyDown moves the selection with the arrow keys, from whichever row has
// the keyboard (or from the selected goal when focus is elsewhere).
function onKeyDown(event, ctx) {
  if (event.key !== "ArrowDown" && event.key !== "ArrowUp") return;
  // Another handler already used this key.
  if (event.defaultPrevented) return;
  // A modified arrow belongs to the browser or the operating system
  // (Alt+Left is Back, Cmd+Arrow jumps, Shift+Arrow selects), not to the list.
  if (event.metaKey || event.ctrlKey || event.altKey || event.shiftKey) return;
  const active = document.activeElement;
  if (isTextField(active)) return;
  // Arrow keys belong to the goal list. Inside the controls of an open goal
  // they would collapse the row the person is working in.
  if (active && active.closest && active.closest(".goal__actions")) return;
  const buttons = Array.from(event.currentTarget.querySelectorAll(".goal__button"));
  if (!buttons.length) return;
  event.preventDefault();
  const selected = ctx.state.selectedGoal || "";
  let index = buttons.indexOf(active);
  if (index < 0) index = buttons.findIndex((button) => button.dataset.goal === selected);
  if (index < 0) index = event.key === "ArrowDown" ? -1 : buttons.length;
  const step = event.key === "ArrowDown" ? 1 : -1;
  const next = buttons[Math.min(Math.max(index + step, 0), buttons.length - 1)];
  if (next) ctx.actions.selectGoal(next.dataset.goal);
}

// filter is what the rail's search field holds. It lives outside the DOM
// because a stream frame rebuilds the rail, and a filter that forgot itself
// would put every goal back a few seconds after someone typed.
let filter = "";
let redrawRail = () => {};

// The search field is built once and moved back in on every render, so what
// was typed (and the caret) survives a frame.
const searchField = h("input", {
  type: "search",
  id: "rail-search",
  class: "field rail__search",
  "aria-label": "Filter goals",
  placeholder: "Filter goals",
  autocomplete: "off",
  oninput: () => {
    filter = searchField.value;
    redrawRail();
  },
  onkeydown: (event) => {
    // Escape clears the filter; the field keeps the keyboard either way.
    if (event.key === "Escape" && filter) {
      event.preventDefault();
      filter = "";
      searchField.value = "";
      redrawRail();
    }
  },
});

export function render(el, ctx) {
  const active = document.activeElement;
  const hadFocus = active !== el && el.contains(active);
  // The filter field is restored on its own, with its caret; the goal-button
  // restore below must not pull the keyboard out of it.
  const searchHadFocus = active === searchField;
  const caret = searchHadFocus ? searchField.selectionStart : null;
  const focusedGoal = hadFocus && active.dataset ? active.dataset.goal || "" : "";
  // A control under an open goal is focused by id, so a stream frame that
  // rebuilds the rail does not pull the keyboard out of it.
  const focusedAction =
    hadFocus && active.dataset && active.dataset.action
      ? { goal: active.dataset.goal || "", action: active.dataset.action }
      : null;
  // Any other control with an id (a goal's links) is found again by that id.
  const focusedId = hadFocus && active.id ? active.id : "";
  const selected = ctx.state.selectedGoal || "";
  // Arming belongs to one goal: opening another (or closing this one) lets it go.
  if (armed.goal && armed.goal !== selected) disarm();
  const needle = filter.trim().toLowerCase();
  const threads = visibleThreads().filter(
    (goal) => !needle || ((goal.title || "") + " " + (goal.project || "")).toLowerCase().includes(needle)
  );
  // A heading per project is only useful when goals of several projects are
  // on screen at once.
  const grouped = !ctx.state.selectedProject && countProjects(threads) > 1;

  const items = [];
  if (!threads.length) {
    const line = needle ? `No goal matches "${filter.trim()}".` : emptyLine(ctx);
    items.push(h("li", { class: "goals__empty empty muted" }, line));
  } else if (grouped) {
    for (const group of byProject(threads)) {
      items.push(
        h(
          "li",
          { class: "goals__group" },
          h("h3", { class: "goals__group-title" }, group.project || "General"),
          h(
            "ol",
            { class: "goals__group-list" },
            group.threads.map((goal) => goalRow(ctx, goal, goal.id === selected))
          )
        )
      );
    }
  } else {
    for (const goal of threads) items.push(goalRow(ctx, goal, goal.id === selected));
  }

  if (searchField.value !== filter) searchField.value = filter;
  mount(
    el,
    searchField,
    h("ol", { class: "rail__goals", onkeydown: (event) => onKeyDown(event, ctx) }, items)
  );
  redrawRail = () => render(el, ctx);

  if (searchHadFocus) {
    searchField.focus();
    searchField.setSelectionRange(caret, caret);
  } else if (hadFocus) {
    const buttons = Array.from(el.querySelectorAll(".goal__button"));
    const actionTarget = focusedAction
      ? document.getElementById(actionId(focusedAction.goal, focusedAction.action))
      : null;
    const idTarget = focusedId ? document.getElementById(focusedId) : null;
    // What had the keyboard wins over what is merely expanded: tabbing to
    // another goal's link and pressing Enter must follow the link, not
    // collapse the goal.
    const wanted = focusedGoal || selected;
    const target =
      (actionTarget && el.contains(actionTarget) ? actionTarget : null) ||
      (idTarget && el.contains(idTarget) ? idTarget : null) ||
      buttons.find((button) => button.dataset.goal === wanted) ||
      buttons[0];
    if (target) target.focus();
  }
}
