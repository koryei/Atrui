// The replay inspector: one goal's build, played back on a clock.
//
// The daemon sends the whole build at once - frames with a time in ms - so the
// player is local: one interval moves the clock forward by the chosen speed,
// and a frame appears the moment the clock passes it. Nothing here changes the
// daemon's state, and the only timer is the one this view owns.

import { h, mount, append } from "../dom.js";
import * as api from "../api.js";

// TICK_MS is how often the clock moves: fine enough to feel continuous, and at
// 20x still only one redraw per 2 s of replay time.
const TICK_MS = 100;

// SPEEDS are the three offered speeds. Choosing one keeps the elapsed time;
// only the rate from that moment on changes.
const SPEEDS = [1, 5, 20];

// KINDS is what each moment is called and how it is coloured. The mark and the
// word are both drawn, so colour is never the only thing that says what a
// frame is.
const KINDS = {
  plan: { mark: "◈", word: "Planning", tone: "plan" },
  planned: { mark: "◈", word: "Planned", tone: "plan" },
  spawn: { mark: "●", word: "Started", tone: "agent" },
  collab: { mark: "⇄", word: "Handoff", tone: "agent" },
  file: { mark: "±", word: "Edited", tone: "file" },
  test_start: { mark: "▸", word: "Testing", tone: "test" },
  test: { mark: "✓", word: "Tests", tone: "test" },
  step: { mark: "·", word: "Step", tone: "agent" },
  finish: { mark: "■", word: "Finished", tone: "agent" },
  merged: { mark: "✓", word: "Merged", tone: "good" },
  failed: { mark: "✗", word: "Failed", tone: "bad" },
  completed: { mark: "◈", word: "Complete", tone: "good" },
};

// clock turns milliseconds into the short "0:12" a player shows. Minutes are
// not capped, so an hour-long build reads "61:05" rather than wrapping.
function clock(ms) {
  const total = Math.max(0, Math.round((ms || 0) / 1000));
  const minutes = Math.floor(total / 60);
  const seconds = total % 60;
  return minutes + ":" + String(seconds).padStart(2, "0");
}

// kindOf is a frame's mark, word and tone. A test is the one kind whose word
// depends on the result, so it says passed or failed in words.
function kindOf(frame) {
  if (frame.kind === "test") {
    return frame.ok
      ? { mark: "✓", word: "Tests passed", tone: "good" }
      : { mark: "✗", word: "Tests failed", tone: "bad" };
  }
  return KINDS[frame.kind] || { mark: "·", word: frame.kind || "Moment", tone: "plain" };
}

// whoOf is the person or agent a frame is about: the two sides of a handoff,
// or the agent that did the work.
function whoOf(frame) {
  if (frame.from || frame.to) return (frame.from || "?") + " → " + (frame.to || "?");
  return frame.agent || "";
}

// tailDetails keeps a run's last lines behind a disclosure: the timeline stays
// one readable line per moment, and the output is there for whoever wants it.
function tailDetails(tail) {
  return h(
    "details",
    { class: "replay-frame__details" },
    h("summary", { class: "replay-frame__summary" }, "Details"),
    h("pre", { class: "replay-frame__tail" }, tail),
  );
}

// frameRow draws one moment as a single line: its time, what kind it was, who
// did it, and what happened - with line counts kept in the mono face.
function frameRow(frame) {
  const kind = kindOf(frame);
  const line = h("div", { class: "replay-frame__line" });
  append(line, [
    h("span", { class: "replay-frame__time num" }, clock(frame.at_ms)),
    h(
      "span",
      { class: "replay-frame__kind" },
      h("span", { class: "replay-frame__mark", "aria-hidden": "true" }, kind.mark),
      kind.word,
    ),
  ]);

  const who = whoOf(frame);
  if (who) append(line, h("span", { class: "replay-frame__who" }, who));
  if (frame.role) append(line, h("span", { class: "replay-frame__meta" }, frame.role));
  if (frame.model) append(line, h("span", { class: "replay-frame__meta num" }, frame.model));
  if (frame.path) append(line, h("span", { class: "replay-frame__path" }, frame.path));
  if (frame.count) {
    append(line, h("span", { class: "replay-frame__count num" }, frame.count + (frame.count === 1 ? " task" : " tasks")));
  }
  if (frame.text) append(line, h("span", { class: "replay-frame__text" }, frame.text));
  if (frame.added || frame.removed) {
    append(line, [
      frame.added ? h("span", { class: "replay-frame__add num" }, "+" + frame.added) : null,
      frame.removed ? h("span", { class: "replay-frame__del num" }, "−" + frame.removed) : null,
    ]);
  }
  if (frame.tail) append(line, tailDetails(frame.tail));

  return h("li", { class: "replay-frame replay-frame--" + kind.tone }, line);
}

// metaLine is the project and state under the title. Either may be missing.
function metaLine(goal) {
  if (!goal) return null;
  const project = goal.project || "";
  const state = goal.state || "";
  if (!project && !state) return null;
  const line = h("p", { class: "replay__meta muted" });
  if (project) append(line, h("span", { class: "replay__project" }, project));
  if (project && state) append(line, h("span", { class: "replay__dot", "aria-hidden": "true" }, " · "));
  if (state) append(line, h("span", { class: "replay__state" }, state));
  return line;
}

// nearBottom says whether the list is already following its end, so a new
// frame scrolls into view only when the reader has not scrolled back.
function nearBottom(list) {
  return list.scrollHeight - list.scrollTop - list.clientHeight < 80;
}

function stopTimer(player) {
  if (player.timer) {
    clearInterval(player.timer);
    player.timer = null;
  }
}

// paint draws the clock, the bar and every frame the elapsed time has reached.
// Frames are revealed in order and never taken back, except by a restart.
function paint(player) {
  // Whether to follow the tail is decided before the new rows are shown: after
  // that the list is already taller, and a fast speed could look like a scroll.
  const follow = player.playing && nearBottom(player.list);
  let fresh = false;
  while (player.revealed < player.frames.length && (player.frames[player.revealed].at_ms || 0) <= player.elapsed) {
    player.rows[player.revealed].hidden = false;
    player.revealed += 1;
    fresh = true;
  }
  if (fresh && follow) {
    player.list.scrollTop = player.list.scrollHeight;
  }

  const now = clock(player.elapsed);
  const total = clock(player.duration);
  player.clockEl.textContent = now + " of " + total;
  const pct = player.duration > 0 ? Math.min(100, (100 * player.elapsed) / player.duration) : 100;
  player.fill.style.width = pct.toFixed(1) + "%";
  player.bar.setAttribute("aria-valuenow", String(Math.round(pct)));
  player.bar.setAttribute("aria-valuetext", now + " of " + total);
  player.play.textContent = player.playing ? "Pause" : "Play";
}

// tick moves the clock by the real time since the last tick, times the speed,
// and stops at the end. It also stops if the inspector moved on without this
// view being asked to redraw - a timer must never outlive the view it belongs
// to.
function tick(player) {
  const inspector = player.state && player.state.inspector;
  if (!inspector || inspector.kind !== "replay" || inspector.goal !== player.goal) {
    player.playing = false;
    stopTimer(player);
    return;
  }
  const now = performance.now();
  const delta = Math.max(0, now - player.last);
  player.last = now;
  player.elapsed = Math.min(player.duration, player.elapsed + delta * player.speed);
  if (player.elapsed >= player.duration) {
    // A finished replay stays finished: it stops at the end rather than looping.
    player.elapsed = player.duration;
    player.playing = false;
    stopTimer(player);
  }
  paint(player);
}

function startTimer(player) {
  if (player.timer) return;
  player.last = performance.now();
  player.timer = setInterval(() => tick(player), TICK_MS);
}

// toggle is the play/pause button. Playing from the end starts over, which is
// what a person pressing play on a finished replay means.
function toggle(player) {
  if (player.playing) {
    player.playing = false;
    stopTimer(player);
    paint(player);
    return;
  }
  if (player.duration <= 0) return;
  if (player.elapsed >= player.duration) {
    player.elapsed = 0;
    player.revealed = 0;
    for (const row of player.rows) row.hidden = true;
    player.list.scrollTop = 0;
  }
  player.playing = true;
  startTimer(player);
  paint(player);
}

// setSpeed keeps the elapsed time and changes only the rate from here on. The
// reference point is reset so the next tick does not count time spent looking
// at the buttons at the old speed.
function setSpeed(player, speed) {
  player.speed = speed;
  for (const [value, button] of player.speedButtons) {
    button.setAttribute("aria-pressed", value === speed ? "true" : "false");
  }
  player.last = performance.now();
}

// mountPlayer draws the header, the controls and the timeline, then starts the
// player paused at zero: nothing moves until a person asks it to.
function mountPlayer(el, data, goal, state) {
  const frames = [...(data.frames || [])].sort((a, b) => (a.at_ms || 0) - (b.at_ms || 0));
  const duration = Math.max(0, Number(data.duration_ms) || 0);

  const play = h("button", { class: "btn btn--primary replay__play", type: "button" }, "Play");
  const speeds = h("div", { class: "replay__speeds", role: "group", "aria-label": "Speed" });
  const clockEl = h("span", { class: "replay__clock num" }, clock(0) + " of " + clock(duration));
  const fill = h("div", { class: "replay__fill" });
  const bar = h(
    "div",
    {
      class: "replay__bar",
      role: "progressbar",
      "aria-label": "Replay progress",
      "aria-valuemin": "0",
      "aria-valuemax": "100",
      "aria-valuenow": "0",
      "aria-valuetext": clock(0) + " of " + clock(duration),
    },
    fill,
  );
  const list = h("ol", { class: "replay__frames scroll", "aria-label": "Moments of the build" });

  const player = {
    el,
    goal,
    state,
    frames,
    duration,
    elapsed: 0,
    speed: 1,
    playing: false,
    timer: null,
    last: 0,
    revealed: 0,
    rows: [],
    list,
    clockEl,
    bar,
    fill,
    play,
    speedButtons: new Map(),
  };

  for (const frame of frames) {
    const row = frameRow(frame);
    row.hidden = true;
    player.rows.push(row);
    append(list, row);
  }

  play.addEventListener("click", () => toggle(player));
  if (duration <= 0) play.disabled = true;
  for (const speed of SPEEDS) {
    const button = h(
      "button",
      {
        class: "replay__speed",
        type: "button",
        "aria-pressed": speed === player.speed ? "true" : "false",
        onclick: () => setSpeed(player, speed),
      },
      speed + "x",
    );
    player.speedButtons.set(speed, button);
    append(speeds, button);
  }

  const title = (data.goal && data.goal.title) || "Goal " + goal;
  mount(
    el,
    h(
      "section",
      { class: "replay", "aria-label": "Replay of " + title, "data-view": "replay" },
      h(
        "header",
        { class: "replay__head" },
        h("h2", { class: "replay__title" }, title),
        metaLine(data.goal),
      ),
      h("div", { class: "replay__player panel" }, h("div", { class: "replay__controls" }, play, speeds, clockEl), bar),
      list,
    ),
  );

  active = player;
  paint(player);
}

function mountEmpty(el, data, goal) {
  const title = (data && data.goal && data.goal.title) || "Goal " + goal;
  mount(
    el,
    h(
      "section",
      { class: "replay", "aria-label": "Replay of " + title, "data-view": "replay" },
      h("h2", { class: "replay__title" }, title),
      metaLine(data && data.goal),
      h("p", { class: "replay__note dim" }, "Nothing was recorded for this build, so there is nothing to replay."),
    ),
  );
}

function mountError(el, goal, err, state) {
  const sentence = err && err.message ? err.message : "The build could not be read.";
  mount(
    el,
    h(
      "section",
      { class: "replay", "aria-label": "Replay of " + goal, "data-view": "replay" },
      h("p", { class: "replay__error", role: "alert" }, sentence),
      h("button", { class: "btn", type: "button", onclick: () => load(el, goal, state) }, "Try again"),
    ),
  );
}

// wanted says whether a slow answer is still the one on screen. The inspector
// may have moved to another goal or another view while the request was on its
// way; the answer is then dropped rather than drawn over the newer view.
function wanted(goal, el, state) {
  if (shown.el !== el || shown.goal !== goal) return false;
  const inspector = state && state.inspector;
  return Boolean(inspector && inspector.kind === "replay" && inspector.goal === goal);
}

function load(el, goal, state) {
  mount(el, h("p", { class: "replay__note dim", role: "status", "data-view": "replay" }, "Reading the build…"));
  api
    .replay(goal)
    .then((data) => {
      if (!wanted(goal, el, state)) return;
      if (!data || !Array.isArray(data.frames) || data.frames.length === 0) {
        mountEmpty(el, data, goal);
        return;
      }
      mountPlayer(el, data, goal, state);
    })
    .catch((err) => {
      if (!wanted(goal, el, state)) return;
      mountError(el, goal, err, state);
    });
}

// shown is what this view last put in the inspector, and active is the player
// whose one interval may be running. The app re-renders the inspector on every
// store change, so both are compared before any work is done.
let shown = { goal: "", el: null };
let active = null;

// stopShown ends the one timer, if any. It is called whenever the inspector
// moves to another view or another goal.
function stopShown() {
  if (active) stopTimer(active);
  active = null;
}

// render draws the replay for { kind: "replay", goal }. It is called on every
// store change, so it does nothing while the same replay is already showing.
export function render(el, ctx) {
  const inspector = ctx.state.inspector || null;
  const isReplay = Boolean(inspector && inspector.kind === "replay" && inspector.goal);
  if (!isReplay) {
    // Another view owns the inspector now; this one's clock must not keep going.
    stopShown();
    shown = { goal: "", el: null };
    return;
  }
  // Another view may have taken the inspector without this one being called,
  // so the content itself must still be a replay (or its loading note) before
  // it is left alone - otherwise a frame during loading starts a second load.
  if (shown.el === el && shown.goal === inspector.goal && el.querySelector('[data-view="replay"]')) return;
  stopShown();
  shown = { goal: inspector.goal, el };
  load(el, inspector.goal, ctx.state);
}
