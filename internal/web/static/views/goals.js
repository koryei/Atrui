// A goal: its state, its tasks and the controls that act on it. The overview
// lists goals in a table (views/overview.js); the one that is opened is drawn
// here, in the drawer on the right.
//
// The view only reads the daemon's picture (ctx.state) and asks the shell to
// change things through ctx.actions; it never touches the state itself.

import { h, mount } from "../dom.js";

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

// ---- what other views use ----------------------------------------------------

export { goalState, slug, progressLine };

// goalBar is a goal's tasks as a row of small cells, one per task, coloured
// by state: emerald done, amber working, crimson stuck, dark waiting. The
// "3 of 7" beside it carries the same facts in words.
export function goalBar(goal, cells = 20) {
  const tasks = goal.tasks || [];
  const bar = h("span", { class: "goal-bar", "aria-hidden": "true" });
  if (!tasks.length) {
    for (let i = 0; i < cells; i++) bar.appendChild(h("span", { class: "goal-bar__seg goal-bar__seg--waiting" }));
    return bar;
  }
  // Each task gets an equal share of the cells, so a goal of 3 tasks and one
  // of 30 draw bars of the same length.
  for (let i = 0; i < cells; i++) {
    const task = tasks[Math.min(tasks.length - 1, Math.floor((i * tasks.length) / cells))];
    bar.appendChild(h("span", { class: `goal-bar__seg goal-bar__seg--${slug(task.state)}` }));
  }
  return bar;
}

// doneCount is "3 of 7", or "" for a goal with no tasks yet.
export function doneCount(goal) {
  const tasks = goal.tasks || [];
  if (!tasks.length) return "";
  return `${tasks.filter((t) => t.state === "done").length} of ${tasks.length}`;
}

// renderGoal draws one goal in the drawer: its state, where it stands, its
// tasks (a stuck one with its note) and the controls that make sense now.
export function renderGoal(el, ctx, goal) {
  const state = goalState(goal);
  const progress = progressLine(goal);
  // Arming belongs to one goal: opening another lets it go.
  if (armed.goal && armed.goal !== goal.id) disarm();
  mount(
    el,
    h(
      "section",
      { class: "drawer-goal", "aria-labelledby": "drawer-goal-title" },
      h(
        "p",
        { class: "drawer-goal__meta" },
        h(
          "span",
          { class: `pill pill--${state.tone || "warn"}` },
          h("span", { "aria-hidden": "true" }, state.glyph),
          " " + state.word,
        ),
        goal.project ? h("span", { class: "drawer-goal__project" }, goal.project) : null,
        goal.author ? h("span", { class: "drawer-goal__project" }, "asked by " + goal.author) : null,
      ),
      h("h2", { class: "drawer-goal__title", id: "drawer-goal-title" }, goal.title || goal.id),
      progress ? h("p", { class: "drawer-goal__progress" }, progress) : null,
      goal.tasks && goal.tasks.length ? h("div", { class: "drawer-goal__bar" }, goalBar(goal, 40), h("span", { class: "num" }, doneCount(goal))) : null,
      goal.needs_you ? h("p", { class: "drawer-goal__needs" }, goal.needs_you) : null,
      goalActions(ctx, goal),
      h("h3", { class: "drawer-goal__label" }, "Tasks"),
      taskList(goal),
    ),
  );
}
