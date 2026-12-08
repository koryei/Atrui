// The app shell: a sidebar, a header, the page (the one region that scrolls),
// a drawer on the right for whatever is opened, and the prompt bar. It is drawn once; a route change or a live update only updates
// the parts that changed, and the composer is never re-created (it holds what
// a person is typing).
import { h, mount, preserveFocus } from "./dom.js";
import { icon } from "./icons.js";
import { enter, glideTabs, roll } from "./motion.js";
import { store, addTurn } from "./store.js";
import * as api from "./api.js";
import { renderGoal } from "./views/goals.js";
import { render as renderOverview } from "./views/overview.js";
import { newestNeeding } from "./views/needs.js";
import { render as renderComposer } from "./views/composer.js";
import { render as renderDiff } from "./views/diff.js";
import { render as renderReplay } from "./views/replay.js";
import { render as renderSwarm } from "./views/swarm.js";
import { render as renderSpend, renderSettings } from "./views/spend.js";
import { render as renderLogin } from "./views/login.js";

const els = {
  header: document.getElementById("header"),
  rail: document.getElementById("rail"),
  main: document.getElementById("main"),
  inspector: document.getElementById("inspector"),
  composer: document.getElementById("composer"),
};

// The four views. The hash is the address, so a view can be linked to.
const routes = { "/": "Overview", "/swarm": "Swarm", "/spend": "Spend", "/settings": "Settings" };

// The sidebar's groups. The first has no heading: it is where everyone starts.
const routeGroups = [
  { label: "", paths: ["/", "/swarm"] },
  { label: "Money", paths: ["/spend"] },
  { label: "Manage", paths: ["/settings"] },
];

// One icon per view, so the tabs read at a glance as well as by name.
const routeIcons = { "/": "workspace", "/swarm": "swarm", "/spend": "spend", "/settings": "settings" };

// ---- the two looks -------------------------------------------------------

// ?look=a or ?look=b switches the two contested details (the streak on the
// active nav item and the hatched budget-card header) so they can be compared
// from side-by-side screenshots. The choice is kept per browser. It is a
// review aid for `atrui demo`, not a shipped setting: the loser is deleted.
function applyLook() {
  let asked = null;
  try {
    asked = new URLSearchParams(location.search).get("look");
  } catch {
    asked = null;
  }
  let kept = "a";
  try {
    if (asked === "a" || asked === "b") localStorage.setItem("atrui-look", asked);
    kept = localStorage.getItem("atrui-look") || "a";
  } catch {
    kept = asked === "b" ? "b" : "a";
  }
  document.documentElement.dataset.look = kept === "b" ? "b" : "a";
}
applyLook();

function route() {
  const raw = location.hash.replace(/^#/, "") || "/";
  return raw in routes ? raw : "/";
}

function money(usd) {
  return "$" + Number(usd || 0).toFixed(2);
}

// ---- header -------------------------------------------------------------

function brand() {
  return h(
    "a",
    { class: "brand", href: "#/", "aria-label": "Atrui, back to the overview" },
    h("img", { src: "static/logo.svg", alt: "", width: 20, height: 20 }),
    h("span", {}, "Atrui"),
  );
}

function tabs() {
  const current = route();
  return h(
    "nav",
    { class: "tabs", "aria-label": "Views" },
    Object.entries(routes).map(([path, name]) =>
      h(
        "a",
        { class: path === current ? "tab tab--on" : "tab", href: "#" + path, "aria-current": path === current ? "page" : null },
        icon(routeIcons[path] || "dot"),
        h("span", null, name),
      ),
    ),
  );
}

// ---- the sidebar ------------------------------------------------------------

// routeCount is the small number beside a view in the sidebar: what in it
// wants attention. Overview counts goals waiting on a person, Swarm the
// agents at work. The others have nothing to count.
function routeCount(path) {
  const status = store.state.status || {};
  if (path === "/") return (status.threads || []).filter((t) => t && t.needs_you).length;
  if (path === "/swarm") return ((status.swarm || {}).agents || []).filter((a) => a.state === "working" || a.state === "testing").length;
  return 0;
}

// sideNav is the sidebar's list of views, the same four the header tabs hold
// on a phone. Each row has its icon, its name and, when there is one, its
// count.
function sideNav() {
  const current = route();
  const item = (path) => {
    const count = routeCount(path);
    return h(
      "a",
      {
        class: "side-nav__item" + (path === current ? " tab--on" : ""),
        href: "#" + path,
        "aria-current": path === current ? "page" : null,
      },
      icon(routeIcons[path] || "dot"),
      h("span", { class: "side-nav__name" }, routes[path]),
      count ? h("span", { class: "side-nav__count num", "aria-label": `${count} waiting` }, String(count)) : null,
    );
  };
  return h(
    "nav",
    { class: "side-nav", "aria-label": "Views" },
    routeGroups.flatMap((group) => [group.label ? h("p", { class: "side-nav__label" }, group.label) : null, ...group.paths.map(item)]),
  );
}

// midnightIn is how long until the daily budgets reset, at midnight UTC.
function midnightIn(now = new Date()) {
  const next = Date.UTC(now.getUTCFullYear(), now.getUTCMonth(), now.getUTCDate() + 1);
  const minutes = Math.max(0, Math.round((next - now.getTime()) / 60000));
  const hours = Math.floor(minutes / 60);
  return hours ? `${hours} h ${minutes % 60} min` : `${minutes} min`;
}

// budgetCard is today's money at the foot of the sidebar: a tile meter and the
// figures, and when the day's limits start again.
function budgetCard() {
  const budget = (store.state.status || {}).budget || {};
  const spent = Number(budget.spent_today_usd || 0);
  const cap = Number(budget.daily_budget_usd || 0);
  if (!(cap > 0)) return null;
  const cells = 32;
  const lit = Math.min(cells, Math.round((spent / cap) * cells));
  const meter = h("span", { class: "side-budget__meter", "aria-hidden": "true" });
  for (let i = 0; i < cells; i++) meter.appendChild(h("span", { class: i < lit ? "side-budget__cell side-budget__cell--on" : "side-budget__cell" }));
  return h(
    "section",
    { class: "side-budget", "aria-label": "Today's budget" },
    h(
      "p",
      { class: "side-budget__head" },
      h("span", null, "Today's budget"),
      h("span", { class: "num" }, `${Math.round((spent / cap) * 100)}%`),
    ),
    meter,
    h(
      "p",
      { class: "side-budget__foot" },
      roll(`${money(spent)} / ${money(cap)}`, "side-budget"),
      h("span", null, "resets in " + midnightIn()),
    ),
  );
}

// buildSidebar lays out the sidebar once: the brand, the views and, at the
// foot, today's budget.
function buildSidebar() {
  mount(
    els.rail,
    h("div", { class: "side__brand" }, brand()),
    h("div", { id: "side-nav-slot" }),
    h("div", { class: "side__spacer" }),
    h("div", { id: "budget-slot" }),
  );
}

// updateSidebar redraws the parts of the sidebar that follow the status.
function updateSidebar() {
  const nav = sideNav();
  mount(document.getElementById("side-nav-slot"), nav);
  glideTabs(nav, "side");
  mount(document.getElementById("budget-slot"), budgetCard());
}

// pageTitle is the bracketed name of the view, the way a terminal names the
// window it is in.
function pageTitle() {
  // Each view carries its own h1 for screen readers; this is the visible
  // name on desktop, so it is not a second heading.
  return h("p", { class: "page-title", "aria-hidden": "true" }, `[${routes[route()]}]`);
}

function connectionPill() {
  switch (store.state.connection) {
    case "live":
      return h("span", { class: "pill pill--ok", title: "The live stream is connected" }, "● live");
    case "reconnecting":
      return h("span", { class: "pill pill--warn", title: "The stream dropped; the last picture is kept" }, "● Reconnecting");
    case "offline":
      return h("span", { class: "pill pill--bad" }, "● offline");
    default:
      return h("span", { class: "pill" }, "● connecting");
  }
}

// peoplePill is who else has the dashboard open. It says nothing until the
// first heartbeat answers, and counts you too (the daemon marks which is you).
// Faces rather than a number: a name's first letters are quicker to tell apart.
function peoplePill() {
  const people = store.state.people || [];
  if (!people.length) return null;
  const names = people.map((p) => p.name + (p.you ? " (you)" : "")).join(", ");
  const initials = (name) =>
    String(name || "?")
      .trim()
      .split(/\s+/)
      .map((word) => word[0])
      .slice(0, 2)
      .join("")
      .toUpperCase();
  const label = people.length === 1 ? "1 here" : `${people.length} here`;
  return h(
    "span",
    { class: "people", title: names },
    people.slice(0, 3).map((p) => h("span", { class: "people__face" + (p.you ? " people__face--you" : "") }, initials(p.name))),
    h("span", { class: "people__count" }, label)
  );
}

// projectSlot holds the project switcher. It is only rebuilt when the list of
// projects changes, so an open dropdown is never closed by a stream frame.
let projectKey = "";

function projectSwitcher() {
  const projects = (store.state.status && store.state.status.projects) || [];
  const select = h(
    "select",
    { class: "field project-select", "aria-label": "Project", onchange: (e) => store.set({ selectedProject: e.target.value }) },
    h("option", { value: "" }, "All projects"),
    projects.map((p) => h("option", { value: p.name }, p.name)),
  );
  select.value = store.state.selectedProject;
  return select;
}

function buildHeader() {
  mount(
    els.header,
    h("span", { class: "header__brand" }, brand()),
    h("span", { id: "tabs-slot" }),
    h("span", { id: "title-slot" }),
    h("span", { class: "header__spacer" }),
    h("span", { id: "project-slot" }),
    h("span", { id: "conn-slot" }),
    h("span", { id: "people-slot" }),
    h("span", { id: "spend-slot", class: "num muted", title: "Spent today, of the daily limit" }),
    h("button", { id: "signout-slot", class: "btn", type: "button", onclick: () => actions.logout() }, "Sign out"),
  );
  mountTabs();
}

// mountTabs draws the tab row and the page title, and glides the tab marker
// to the current tab.
function mountTabs() {
  const nav = tabs();
  mount(document.getElementById("tabs-slot"), nav);
  glideTabs(nav);
  mount(document.getElementById("title-slot"), pageTitle());
}

// Escape closes the drawer and puts the keyboard back on what opened it. A
// view that already handled the key (the composer's menus) says so with
// preventDefault, and is left alone.
document.addEventListener("keydown", (event) => {
  if (event.key !== "Escape" || event.defaultPrevented) return;
  if (!drawerOpen()) return;
  event.preventDefault();
  actions.closeDrawer();
});

function updateHeader() {
  const status = store.state.status || {};
  const budget = status.budget || {};
  const projects = status.projects || [];
  mount(document.getElementById("conn-slot"), connectionPill());
  mount(document.getElementById("people-slot"), peoplePill());
  // Signing out is only offered to someone who is in.
  document.getElementById("signout-slot").hidden = store.state.auth.loginOff || store.state.auth.loginRequired;
  mount(document.getElementById("spend-slot"), roll(`${money(budget.spent_today_usd)} of ${money(budget.daily_budget_usd)}`, "header-spend"));
  const key = projects.map((p) => p.name).join("\u0000");
  if (key !== projectKey) {
    projectKey = key;
    mount(document.getElementById("project-slot"), projectSwitcher());
  }
}

// ---- regions ------------------------------------------------------------

// main draws the view the address names.
function main() {
  const auth = store.state.auth;
  if (auth.loginRequired) {
    renderLogin(els.main, ctx());
    return;
  }
  switch (route()) {
    case "/swarm":
      renderSwarm(els.main, ctx());
      return;
    case "/spend":
      renderSpend(els.main, ctx());
      return;
    case "/settings":
      renderSettings(els.main, ctx());
      return;
  }
  renderOverview(els.main, ctx());
}

// ---- the drawer -------------------------------------------------------------------

// What the drawer shows: a change (diff), a replay, or an open goal. Nothing
// open means no drawer: the page keeps the whole width.
function openGoal() {
  const id = store.state.selectedGoal;
  if (!id) return null;
  return ((store.state.status || {}).threads || []).find((t) => t.id === id) || null;
}

function drawerOpen() {
  return !!store.state.inspector || !!openGoal();
}

function drawerTitle() {
  const view = store.state.inspector;
  if (view && view.kind === "replay") return "Replay";
  if (view) return "Change";
  return "Goal";
}

// The drawer's frame is built once: a bar with its name and a close button,
// and the body the views draw into.
const drawerName = h("h2", { class: "drawer__name", id: "drawer-name" });
const drawerBody = h("div", { class: "drawer__body" });
function buildDrawer() {
  els.inspector.setAttribute("aria-labelledby", "drawer-name");
  els.inspector.removeAttribute("aria-label");
  mount(
    els.inspector,
    h(
      "div",
      { class: "drawer__bar" },
      drawerName,
      h(
        "button",
        { class: "btn drawer__close", type: "button", "aria-label": "Close", "aria-keyshortcuts": "Escape", onclick: () => actions.closeDrawer() },
        icon("close", 14),
        h("kbd", { class: "key" }, "Esc"),
      ),
    ),
    drawerBody,
  );
}

let wasOpen = false;
function inspector() {
  const open = drawerOpen();
  document.getElementById("app").classList.toggle("app--drawer", open);
  els.inspector.hidden = !open;
  if (!open) {
    mount(drawerBody);
    wasOpen = false;
    return;
  }
  drawerName.textContent = drawerTitle();
  const view = store.state.inspector;
  if (view && view.kind === "replay") renderReplay(drawerBody, ctx());
  else if (view) renderDiff(drawerBody, ctx());
  else renderGoal(drawerBody, ctx(), openGoal());
  // Opening moves the keyboard into the drawer, so the next Tab reaches its
  // controls rather than the rest of the page.
  if (!wasOpen) {
    wasOpen = true;
    els.inspector.focus();
  }
}

// applyLogin takes the rail, the inspector and the composer away while a
// stranger is at the sign-in screen: there is nothing behind the door yet.
function applyLogin() {
  const behind = !!store.state.auth.loginRequired;
  for (const el of [els.rail, els.composer]) el.hidden = behind;
  if (behind) els.inspector.hidden = true;
  els.rail.parentElement.classList.toggle("app__body--single", behind);
  document.getElementById("app").classList.toggle("app--login", behind);
}

// ctx is what every view gets: the picture to read and the actions to ask for
// a change. Views never call the store or the daemon to change anything.
function ctx() {
  return { state: store.state, actions };
}

// reply carries out an action that answers with a plain sentence, and shows
// that sentence as the orchestrator's next turn.
async function reply(promise) {
  try {
    const result = await promise;
    if (result && result.message) addTurn("atrui", result.message);
    store.set({ toast: null });
  } catch (err) {
    store.set({ toast: err.message });
  }
}

// The actions. Each one is a single promise. A failure is put in the toast,
// except say and login, whose callers show the failure where the person is
// looking (the composer keeps the draft; the login screen shows the countdown).
const actions = {
  // say sends one line to the orchestrator and turns the reply into a turn.
  // It rejects on failure so the composer keeps the typed line.
  say: async (text, mode) => {
    const line = (text || store.state.draft || "").trim();
    if (!line) return null;
    try {
      const result = await api.say(line, store.state.selectedProject, mode);
      addTurn("you", line, mode);
      // A started goal gets its own amber line from the composer; repeating
      // the daemon's "Planning..." under it would say the same thing twice.
      if (!(result && result.goal_id)) addTurn("atrui", result.answer || "Done.");
      store.set({ toast: null });
      return result;
    } catch (err) {
      store.set({ toast: err.message });
      throw err;
    }
  },

  answer: (goal, choice) => reply(api.answer(goal, choice)),
  ship: (goal) => reply(api.ship(goal)),
  rollback: (goal) => reply(api.rollback(goal)),
  steer: (goal, action, task) => reply(api.steer(goal, action, task)),
  recover: (goal, choice) => reply(api.recover(goal, choice)),
  // The budget view shows a failure beside the field it belongs to, so this
  // one does not also toast: it lets the error through to its caller.
  setBudget: (project, usd) =>
    api.setBudget(project, usd).then((result) => {
      if (result && result.message) addTurn("atrui", result.message);
      return result;
    }),

  // Opening a goal closes a change or replay that was open: the drawer shows
  // one thing at a time.
  selectGoal: (goal) => store.set({ selectedGoal: goal, inspector: null }),
  // closeDrawer puts the keyboard back on the row or line that opened it.
  closeDrawer: () => {
    const goal = store.state.selectedGoal;
    store.set({ selectedGoal: "", inspector: null });
    const back = goal ? els.main.querySelector(`[data-goal="${CSS.escape(goal)}"]`) : null;
    (back || els.main).focus();
  },
  selectProject: (name) => store.set({ selectedProject: name }),
  openInspector: (view) => store.set({ inspector: view }),

  // login signs in and re-reads who this browser is. Its error is left to the
  // login view, which shows the server's sentence and counts the lock down.
  login: async (code) => {
    await api.login(code);
    const me = await api.get("api/me");
    store.set({ auth: { role: me.role || "", canSubmit: !!me.can_submit, loginRequired: !!me.login_required, loginOff: !!me.login_off } });
    if (!store.state.auth.loginRequired) startLive();
  },

  logout: async () => {
    try {
      await api.logout();
      stopLive();
      // A shared browser must not hand the next person the last one's draft,
      // conversation, selected goal or picture.
      store.set({ status: null, people: [], conversation: [], selectedGoal: "", inspector: null, draft: "", toast: null, connection: "offline" });
      const me = await api.get("api/me");
      store.set({ auth: { role: me.role || "", canSubmit: !!me.can_submit, loginRequired: !!me.login_required, loginOff: !!me.login_off } });
    } catch (err) {
      store.set({ toast: err.message });
    }
  },
};

// ---- wiring -------------------------------------------------------------

// The announcer is a live region outside every re-rendered region: a card that
// starts needing a person is announced once, not on every stream frame.
//
// The needs card itself must never carry aria-live: it is rebuilt on every
// frame, and a live region there would read the whole card aloud again and
// again. This one region speaks for it, and only when what it would say has
// really changed.
const announcer = h("div", { class: "sr-only", "aria-live": "assertive", "aria-atomic": "true" });
document.body.appendChild(announcer);

// What was announced last: the id of the needs card on screen, and a key for
// the recovery card (its goal and sentence). A frame that draws the same card
// again changes neither, so it stays quiet. The region is emptied once the
// cards are gone, so the same goal needing a person again later counts as new.
// (The shortcut list below is built before the announcements are wired, so a
// key pressed in it never reaches the page's own handlers.)
let announcedNeed = "";
let announcedRecovery = "";

function recoveryKey(recovery) {
  if (!recovery) return "";
  return (recovery.goal || "") + "\u0000" + (recovery.message || "");
}

function announceNeeds() {
  const status = store.state.status;
  if (!status) return;
  // The card shows the newest goal waiting on a person, so the announcer says
  // the same one; announcing another would describe a card that is not there.
  const waiting = newestNeeding(status.threads || []);
  const needId = waiting ? waiting.id : "";
  const recovery = status.recovery || null;
  const recoveryId = recoveryKey(recovery);

  const fresh = [];
  if (needId && needId !== announcedNeed) {
    fresh.push(`A goal needs you: ${waiting.title}. ${waiting.needs_you}`);
  }
  if (recoveryId && recoveryId !== announcedRecovery) {
    fresh.push(`A goal could not start: ${(recovery && recovery.message) || "the project's own tests already fail"}.`);
  }
  announcedNeed = needId;
  announcedRecovery = recoveryId;

  // Both cards appearing in one frame are one sentence, not two: a second
  // write to an assertive region can cut the first one off unheard.
  if (fresh.length) announcer.textContent = fresh.join(" ");
  else if (!needId && !recoveryId) announcer.textContent = "";
}

// focusKey names the controls that can be found again after a region is
// rebuilt. The rail restores its own focus; this is for #main and #inspector,
// whose contents are replaced whole on every stream frame.
function focusKey(el) {
  if (!el || el === document.body) return null;
  return {
    id: el.id || "",
    need: el.getAttribute("data-need-choice") || "",
    action: el.getAttribute("data-action") || "",
    goal: el.getAttribute("data-goal") || "",
  };
}

function findFocusTarget(root, key, active) {
  let target = key.id ? document.getElementById(key.id) : null;
  if (target && !root.contains(target)) target = null;
  if (!target && key.need) target = root.querySelector(`[data-need-choice="${key.need}"]`);
  if (!target && key.action && key.goal) target = root.querySelector(`[data-action="${key.action}"][data-goal="${key.goal}"]`);
  // Last resort: the same kind of element saying the same thing. Views that
  // rebuild a list give their controls no id, but their words are stable.
  if (!target && active) {
    const text = (active.textContent || "").trim();
    if (text) {
      const tag = active.tagName.toLowerCase();
      target = Array.from(root.querySelectorAll(tag)).find((e) => (e.textContent || "").trim() === text) || null;
    }
  }
  return target;
}

// keepFocus runs update and puts the keyboard back where it was, by identity
// rather than by node: the old node is gone once the region is rebuilt, but the
// control it stood for is usually there again.
function keepFocus(root, update) {
  const active = document.activeElement;
  const inside = active && root.contains(active);
  const key = inside ? focusKey(active) : null;
  const start = inside && "selectionStart" in active ? active.selectionStart : null;
  const end = inside && "selectionEnd" in active ? active.selectionEnd : null;
  update();
  if (!key) return;
  const target = findFocusTarget(root, key, active);
  if (!target) return;
  target.focus();
  if (start !== null && end !== null && "setSelectionRange" in target) target.setSelectionRange(start, end);
}

// last is a snapshot of the values a region was last drawn from, so a region is
// redrawn only when its input really changed (the store replaces a value, it
// never mutates one in place).
let last = { status: undefined, auth: undefined, inspector: undefined, project: undefined, goal: undefined };
let lastRoute = "";
let hadPicture = false;

// viewParts is what a view is made of, for its entrance: the children of its
// one root section, or the region's own children when it has several.
function viewParts(region) {
  const kids = Array.from(region.children);
  if (kids.length === 1 && kids[0].children.length > 1) return Array.from(kids[0].children);
  return kids;
}

function render() {
  const s = store.state;
  const statusChanged = s.status !== last.status;
  const authChanged = s.auth !== last.auth;
  const inspectorChanged = s.inspector !== last.inspector;
  const selectionChanged = s.selectedProject !== last.project || s.selectedGoal !== last.goal;
  const routeChanged = route() !== lastRoute;
  last = { status: s.status, auth: s.auth, inspector: s.inspector, project: s.selectedProject, goal: s.selectedGoal };
  lastRoute = route();

  preserveFocus(() => {
    updateHeader();
    if (statusChanged || routeChanged) updateSidebar();
    applyLogin();
    // The overview's table follows the open goal and the chosen project.
    if (statusChanged || authChanged || routeChanged || selectionChanged) keepFocus(els.main, main);
    if (inspectorChanged || statusChanged || selectionChanged) keepFocus(els.inspector, inspector);
    // A view comes in part by part when it is first shown: on a route change,
    // and once when the daemon's first picture arrives. Stream frames do not.
    const firstPicture = statusChanged && !hadPicture && !!s.status;
    if (firstPicture) hadPicture = true;
    if (routeChanged || firstPicture) enter(viewParts(els.main));
    // The composer never re-creates its field, so it is safe to update it on
    // every change; it is what notices a new conversation turn.
    renderComposer(els.composer, ctx());
    announceNeeds();
    updateTitle();
    updateIPC();
    updateToast();
  });
}

// updateTitle puts the number of goals waiting on a person in the tab's title,
// so a tab left in the background still says that something is waiting.
function updateTitle() {
  const waiting = ((store.state.status || {}).threads || []).filter((t) => t && t.needs_you).length;
  document.title = waiting ? `(${waiting}) needs you · Atrui` : "Atrui";
}

// updateIPC shows the measured speed of the agent socket, and nothing until
// there is a measurement: a number that was never measured is not shown.
function updateIPC() {
  const el = document.getElementById("ipc");
  if (!el) return;
  const ipc = (store.state.status || {}).ipc;
  el.hidden = !ipc;
  if (!ipc) return;
  el.textContent = `Agent socket · p50 ${Math.round(ipc.p50_micros)} µs · p95 ${Math.round(ipc.p95_micros)} µs`;
  el.className = "credit__ipc num " + (ipc.within_budget ? "muted" : "pill--warn");
  el.title = ipc.within_budget ? "Within the 0.5 ms promise" : "slower than the 0.5 ms promise";
}

// The toast is the only place a failed action is reported. The visible slot is
// not in the markup yet, so when it is missing the same sentence goes to this
// hidden alert: a failure must never be silent for a screen reader either.
const alertRegion = h("div", { class: "sr-only", role: "alert" });
document.body.appendChild(alertRegion);

function updateToast() {
  const message = store.state.toast || "";
  const slot = document.getElementById("toast-slot");
  if (slot) {
    slot.hidden = !message;
    slot.textContent = message;
    slot.className = message ? "composer__toast pill pill--bad" : "composer__toast";
    // Sit just above the composer, whose height changes with the conversation
    // and the phone, instead of a guessed offset that could cover the hint.
    if (message) {
      const top = els.composer.getBoundingClientRect().top;
      slot.style.bottom = `${Math.max(8, window.innerHeight - top + 8)}px`;
    }
    return;
  }
  alertRegion.textContent = message;
}

window.addEventListener("hashchange", () => {
  mountTabs();
  render();
});

buildHeader();
buildSidebar();
buildDrawer();
store.subscribe(render);

// The narrow-screen sheets are pinned below the header, and the header wraps
// onto a second row on a phone, so its height is measured rather than assumed
// (the stylesheet keeps 49px as the before-JavaScript default).
function trackHeaderHeight() {
  const header = document.getElementById("header");
  if (!header) return;
  const set = () => document.documentElement.style.setProperty("--header-h", `${header.offsetHeight}px`);
  set();
  if (typeof ResizeObserver === "function") new ResizeObserver(set).observe(header);
  else window.addEventListener("resize", set);
}

trackHeaderHeight();

// ---- the keyboard --------------------------------------------------------

// isTyping says whether a key belongs to a field rather than to the page.
function isTyping(node) {
  if (!node) return false;
  if (node.isContentEditable) return true;
  return ["INPUT", "TEXTAREA", "SELECT"].includes(node.tagName);
}

// The keys the console itself listens for. Only what really works is listed.
const shortcutRows = [
  ["/", "Jump to the prompt"],
  ["@", "In the prompt: a project file"],
  ["/ in the prompt", "In the prompt: the commands"],
  ["Enter in the prompt", "Send · Shift+Enter for a new line"],
  ["← →", "Choose an answer on a card that needs you"],
  ["Enter", "Send the highlighted answer"],
  ["← → on the switch", "Talk or Build in the prompt"],
  ["Esc", "Close the drawer or a menu"],
  ["?", "This list"],
];

const shortcuts = h(
  "div",
  {
    class: "shortcuts panel",
    role: "dialog",
    "aria-modal": "true",
    "aria-label": "Keyboard shortcuts",
    tabindex: "-1",
    hidden: true,
  },
  h("h2", { class: "shortcuts__title" }, "Keyboard"),
  h(
    "dl",
    { class: "shortcuts__list" },
    shortcutRows.flatMap(([keys, what]) => [
      h("dt", { class: "shortcuts__keys" }, keys),
      h("dd", { class: "shortcuts__what" }, what),
    ])
  ),
  h("button", { class: "btn shortcuts__close", type: "button", onclick: () => toggleShortcuts(false) }, "Close")
);
document.body.appendChild(shortcuts);

let shortcutOpener = null;

function toggleShortcuts(open) {
  const show = open === undefined ? shortcuts.hidden : open;
  if (show === !shortcuts.hidden) return;
  if (show) {
    shortcutOpener = document.activeElement;
    shortcuts.hidden = false;
    shortcuts.focus();
  } else {
    shortcuts.hidden = true;
    if (shortcutOpener && document.contains(shortcutOpener)) shortcutOpener.focus();
    shortcutOpener = null;
  }
}

// Escape closes the list from inside it, before any page handler sees it.
shortcuts.addEventListener("keydown", (event) => {
  if (event.key !== "Escape") return;
  event.preventDefault();
  toggleShortcuts(false);
});

document.addEventListener("keydown", (event) => {
  if (event.defaultPrevented || event.metaKey || event.ctrlKey || event.altKey) return;
  // The list closes on Escape even when the keyboard wandered out of it.
  if (event.key === "Escape" && !shortcuts.hidden) {
    event.preventDefault();
    toggleShortcuts(false);
    return;
  }
  if (isTyping(event.target)) return;
  if (event.key === "/") {
    event.preventDefault();
    const input = document.getElementById("composer-input");
    if (input) input.focus();
  } else if (event.key === "?") {
    event.preventDefault();
    toggleShortcuts();
  }
});

// ---- live ----------------------------------------------------------------

// Nothing live runs before a person is in: the stream and the presence
// heartbeat are behind the door, and a visitor looking at the sign-in screen
// has no business asking for the daemon's picture (the guard answers 401, and
// EventSource would keep retrying against it).
let live = false;
let beatTimer = null;
let lastFocus = null;
let stopStream = null;
let unwatchFocus = null;
let beatSeq = 0;

function startLive() {
  if (live) return;
  live = true;
  // The stream writes the picture and nothing else: the draft is the composer's.
  stopStream = api.stream(
    (status) => store.set({ status }),
    (connection) => store.set({ connection }),
  );
  // Presence: say who is here and which goal they are looking at, every 15 s
  // (the daemon forgets a person after 20), and at once when the focus changes.
  beat();
  beatTimer = setInterval(() => beat(), 15000);
  unwatchFocus = store.subscribe(() => {
    if (store.state.selectedGoal !== lastFocus) beat();
  });
}

// stopLive closes the stream and the heartbeat. Without it, signing out left
// the old session's stream open and its frames kept arriving on the sign-in
// screen.
function stopLive() {
  if (!live) return;
  live = false;
  if (stopStream) {
    stopStream();
    stopStream = null;
  }
  if (unwatchFocus) {
    unwatchFocus();
    unwatchFocus = null;
  }
  if (beatTimer !== null) {
    clearInterval(beatTimer);
    beatTimer = null;
  }
  lastFocus = null;
  beatSeq++; // an answer still on its way is dropped
}

async function beat() {
  const seq = ++beatSeq;
  lastFocus = store.state.selectedGoal;
  try {
    const view = await api.presence(lastFocus);
    // Two beats can overlap (a fast goal change, a slow daemon); the older
    // answer must not overwrite the newer one.
    if (seq !== beatSeq) return;
    store.set({ people: (view && view.people) || [] });
  } catch {
    // Presence is a nicety: a dashboard that cannot say who is here still works.
  }
}

// boot asks who this browser is, then opens the live parts only if it may.
async function boot() {
  try {
    const me = await api.get("api/me");
    store.set({
      auth: { role: me.role || "", canSubmit: !!me.can_submit, loginRequired: !!me.login_required, loginOff: !!me.login_off },
    });
  } catch {
    store.set({ auth: { role: "", canSubmit: false, loginRequired: false, loginOff: true } });
  }
  if (!store.state.auth.loginRequired) startLive();
}

boot();
