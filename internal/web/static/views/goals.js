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
const GOAL_STATES = {
  planning: { glyph: "●", word: "planning" },
  working: { glyph: "●", word: "working" },
  done: { glyph: "✓", word: "done" },
  "needs you": { glyph: "✗", word: "needs you" },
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
  parts.push(`${counts.done} of ${tasks.length} tasks done`);
  if (counts.working) parts.push(`${counts.working} working`);
  if (counts.stuck) parts.push(`${counts.stuck} stuck`);
  return parts.join(" · ");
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
          { class: `goal__state goal__state--${slug(goal.state)}` },
          h("span", { "aria-hidden": "true" }, state.glyph),
          " " + state.word
        )
      ),
      h("span", { class: "goal__title" }, goal.title || goal.id),
      progress ? h("span", { class: "goal__progress", title: progress }, progress) : null
    ),
    h("div", { class: "goal__tasks", id: tasksId, hidden: !expanded }, expanded ? taskList(goal) : null)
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

// onKeyDown moves the selection with the arrow keys, from whichever row has
// the keyboard (or from the selected goal when focus is elsewhere).
function onKeyDown(event, ctx) {
  if (event.key !== "ArrowDown" && event.key !== "ArrowUp") return;
  const buttons = Array.from(event.currentTarget.querySelectorAll(".goal__button"));
  if (!buttons.length) return;
  event.preventDefault();
  const selected = ctx.state.selectedGoal || "";
  const active = document.activeElement;
  let index = buttons.indexOf(active);
  if (index < 0) index = buttons.findIndex((button) => button.dataset.goal === selected);
  if (index < 0) index = event.key === "ArrowDown" ? -1 : buttons.length;
  const step = event.key === "ArrowDown" ? 1 : -1;
  const next = buttons[Math.min(Math.max(index + step, 0), buttons.length - 1)];
  if (next) ctx.actions.selectGoal(next.dataset.goal);
}

export function render(el, ctx) {
  const active = document.activeElement;
  const hadFocus = active !== el && el.contains(active);
  const focusedGoal = hadFocus && active.dataset ? active.dataset.goal || "" : "";
  const selected = ctx.state.selectedGoal || "";
  const threads = visibleThreads();
  // A heading per project is only useful when goals of several projects are
  // on screen at once.
  const grouped = !ctx.state.selectedProject && countProjects(threads) > 1;

  const items = [];
  if (!threads.length) {
    items.push(h("li", { class: "goals__empty empty muted" }, emptyLine(ctx)));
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

  mount(
    el,
    h("ol", { class: "rail__goals", onkeydown: (event) => onKeyDown(event, ctx) }, items)
  );

  if (hadFocus) {
    const buttons = Array.from(el.querySelectorAll(".goal__button"));
    const wanted = selected || focusedGoal;
    const target = buttons.find((button) => button.dataset.goal === wanted) || buttons[0];
    if (target) target.focus();
  }
}
