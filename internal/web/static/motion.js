// Motion for the console: a few small movements that say "this just changed",
// never decoration for its own sake. Built on Motion's small element animator
// (lib/motion.js), which runs on the browser's own animation engine.
//
// The rules every function here keeps:
//   - Something that happens every couple of seconds (a stream frame) never
//     moves unless its value really changed.
//   - Movement, scale and blur only run when the person has not asked for
//     less motion; then a short fade stands in, or nothing at all.
//   - Every change is also shown without motion (the new number, the new
//     colour, the new line), so motion is never the only signal.

import { animate, spring, stagger } from "./lib/motion.js";

const EASE = [0.2, 0, 0, 1];
const SPRING = { type: spring, duration: 0.45, bounce: 0 };

// calm says whether the person asked for less motion. Read each time: the
// setting can change while the page is open.
export function calm() {
  return typeof matchMedia === "function" && matchMedia("(prefers-reduced-motion: reduce)").matches;
}

// safely runs an animation and swallows failures: a browser that cannot
// animate something still shows its final state, which is all that matters.
function safely(run) {
  try {
    return run();
  } catch {
    return null;
  }
}

// ---- the tab marker --------------------------------------------------------

// The marker is one block behind the current tab that glides to the next one
// on a route change, so the eye follows where it went. Its last place is kept
// here because the tab row is rebuilt on every route change.
// One remembered place per marker: the header tabs and the sidebar each have
// their own, keyed by the name the caller gives.
const lastPlace = new Map();

export function glideTabs(nav, key = "tabs") {
  const lastTab = lastPlace.get(key) || null;
  const current = nav.querySelector(".tab--on");
  let marker = nav.querySelector(".tabs__marker");
  if (!marker) {
    marker = document.createElement("span");
    marker.className = "tabs__marker";
    marker.setAttribute("aria-hidden", "true");
    nav.prepend(marker);
  }
  if (!current) {
    marker.style.opacity = "0";
    return;
  }
  const place = { x: current.offsetLeft, w: current.offsetWidth, h: current.offsetHeight, y: current.offsetTop };
  const to = { transform: `translate(${place.x}px, ${place.y}px)`, width: `${place.w}px`, height: `${place.h}px`, opacity: "1" };
  if (!lastTab || calm()) {
    Object.assign(marker.style, to);
  } else {
    Object.assign(marker.style, {
      transform: `translate(${lastTab.x}px, ${lastTab.y}px)`,
      width: `${lastTab.w}px`,
      height: `${lastTab.h}px`,
      opacity: "1",
    });
    safely(() =>
      animate(marker, { transform: to.transform, width: to.width, height: to.height }, SPRING).finished.then(() =>
        Object.assign(marker.style, to),
      ),
    );
  }
  lastPlace.set(key, place);
}

// ---- rolling digits ---------------------------------------------------------

// Each figure remembers the text it last showed, by a key the caller picks.
const shown = new Map();

// roll returns a figure whose digits roll from the last value to this one,
// like a mechanical counter. Only the digits that changed move. The figure
// reads as its plain text to a screen reader, and when nothing changed (most
// stream frames) it is built already at rest.
export function roll(text, key, attrs = {}) {
  const value = String(text);
  const before = shown.get(key);
  shown.set(key, value);
  const outer = document.createElement("span");
  for (const [name, val] of Object.entries(attrs)) outer.setAttribute(name, val);
  outer.classList.add("roll");
  outer.setAttribute("aria-label", value);
  outer.setAttribute("role", "text");
  const moving = [];
  const comparable = before !== undefined && before.length === value.length && before !== value && !calm();
  for (let i = 0; i < value.length; i++) {
    const ch = value[i];
    if (!/[0-9]/.test(ch)) {
      const plain = document.createElement("span");
      plain.setAttribute("aria-hidden", "true");
      plain.textContent = ch;
      outer.appendChild(plain);
      continue;
    }
    const digit = Number(ch);
    const column = document.createElement("span");
    column.className = "roll__col";
    column.setAttribute("aria-hidden", "true");
    const reel = document.createElement("span");
    reel.className = "roll__reel";
    for (let d = 0; d <= 9; d++) {
      const face = document.createElement("span");
      face.textContent = String(d);
      reel.appendChild(face);
    }
    const from = comparable && /[0-9]/.test(before[i]) ? Number(before[i]) : digit;
    reel.style.transform = `translateY(${-from * 10}%)`;
    column.appendChild(reel);
    outer.appendChild(column);
    if (from !== digit) moving.push({ reel, to: digit });
  }
  if (moving.length) {
    // After the figure is on the page, roll each changed digit to its place.
    requestAnimationFrame(() => {
      moving.forEach(({ reel, to }, i) => {
        const end = `translateY(${-to * 10}%)`;
        safely(() =>
          animate(reel, { transform: end }, { duration: 0.6, ease: EASE, delay: i * 0.04 }).finished.then(() => {
            reel.style.transform = end;
          }),
        );
      });
    });
  }
  return outer;
}

// ---- entrances --------------------------------------------------------------

// enter brings a view's parts in one after another, 100 ms apart, the first
// time the view is shown. It is for route changes only, never stream frames.
export function enter(parts) {
  const list = Array.from(parts || []).filter(Boolean);
  if (!list.length) return;
  if (calm()) {
    safely(() => animate(list, { opacity: [0, 1] }, { duration: 0.2, ease: "linear" }));
    return;
  }
  safely(() =>
    animate(
      list,
      { opacity: [0, 1], filter: ["blur(4px)", "blur(0px)"], transform: ["translateY(12px)", "translateY(0px)"] },
      { duration: 0.3, ease: "easeOut", delay: stagger(0.1) },
    ),
  );
  // Tile meters and gauge ticks inside then fill from the left, a short wave
  // that shows the reading being taken.
  for (const part of list) wave(part);
}

// wave fills the lit tiles and ticks inside a part, left to right, and draws
// a chart's outline along the same path.
export function wave(root) {
  if (calm()) return;
  for (const line of root.querySelectorAll(".dots__line polyline")) {
    // pathLength="1" on the line makes one dash its whole length.
    line.style.strokeDasharray = "1";
    safely(() =>
      animate(line, { strokeDashoffset: [1, 0] }, { duration: 0.9, ease: EASE, delay: 0.2 }).finished.then(() => {
        line.style.strokeDasharray = "";
      }),
    );
  }
  // A chart fills column by column (a dense chart has well over a thousand
  // dots, too many to move one by one); meters fill cell by cell.
  const parts = [
    ...root.querySelectorAll(".dots__col"),
    ...root.querySelectorAll(".cells__cell[class*='cells__cell--'], .meter__dot--on, .goal-bar__seg:not(.goal-bar__seg--waiting)"),
  ];
  if (!parts.length) return;
  // However many parts there are, the whole wave takes at most 0.6 s.
  const step = Math.min(0.008, 0.6 / parts.length);
  safely(() => animate(parts, { opacity: [0, 1] }, { duration: 0.25, ease: "easeOut", delay: stagger(step, { startDelay: 0.15 }) }));
}

// ---- new lines --------------------------------------------------------------

// arrive eases in elements that were not on the screen a moment ago: a new
// line at the top of the feed, a new goal in the rail. seen holds the keys
// already shown, so a stream frame that rebuilds the list moves nothing old.
const seen = new Map(); // list name -> Set of keys

export function arrive(list, items) {
  const known = seen.get(list);
  const keys = new Set(items.map((item) => item.key));
  seen.set(list, keys);
  // The first draw of a list is not "new": everything would slide in at once.
  if (!known) return;
  const fresh = items.filter((item) => !known.has(item.key)).map((item) => item.el);
  if (!fresh.length) return;
  if (calm()) {
    safely(() => animate(fresh, { opacity: [0, 1] }, { duration: 0.2 }));
    return;
  }
  safely(() =>
    animate(
      fresh,
      { opacity: [0, 1], transform: ["translateY(-8px)", "translateY(0px)"], filter: ["blur(4px)", "blur(0px)"] },
      { ...SPRING, delay: stagger(0.05) },
    ),
  );
}

// pulse marks one element that just changed state with a brief lift, the
// "look here" of a goal that moved on.
export function pulse(el) {
  if (!el || calm()) return;
  safely(() => animate(el, { transform: ["scale(1)", "scale(1.6)", "scale(1)"] }, { duration: 0.5, ease: EASE }));
}
