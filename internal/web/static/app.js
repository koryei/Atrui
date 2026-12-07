// The app shell: a header, three regions that scroll independently, and the
// prompt bar. It is drawn once; a route change or a live update only updates
// the parts that changed, and the composer is never re-rendered (it holds what
// a person is typing).
import { h, mount, preserveFocus } from "./dom.js";
import { store, addTurn } from "./store.js";
import * as api from "./api.js";

const els = {
  header: document.getElementById("header"),
  rail: document.getElementById("rail"),
  main: document.getElementById("main"),
  inspector: document.getElementById("inspector"),
  composer: document.getElementById("composer"),
};

// The four views. The hash is the address, so a view can be linked to.
const routes = { "/": "Workspace", "/swarm": "Swarm", "/spend": "Spend", "/settings": "Settings" };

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
    { class: "brand", href: "#/", "aria-label": "Atrui, back to the workspace" },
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
        name,
      ),
    ),
  );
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
    brand(),
    h("span", { id: "tabs-slot" }),
    h("span", { class: "header__spacer" }),
    h("span", { id: "project-slot" }),
    h("span", { id: "conn-slot" }),
    h("span", { id: "spend-slot", class: "num muted", title: "Spent today, of the daily limit" }),
  );
  mount(document.getElementById("tabs-slot"), tabs());
}

function updateHeader() {
  const status = store.state.status || {};
  const budget = status.budget || {};
  const projects = status.projects || [];
  mount(document.getElementById("conn-slot"), connectionPill());
  const spend = document.getElementById("spend-slot");
  if (spend) spend.textContent = `${money(budget.spent_today_usd)} of ${money(budget.daily_budget_usd)}`;
  const key = projects.map((p) => p.name).join("\u0000");
  if (key !== projectKey) {
    projectKey = key;
    mount(document.getElementById("project-slot"), projectSwitcher());
  }
}

// ---- regions ------------------------------------------------------------

function rail() {
  mount(els.rail, h("p", { class: "empty dim" }, "No goals yet. Type what you want built below."));
}

function loginPanel() {
  return h(
    "div",
    { class: "panel signin" },
    h("h1", { class: "view__title" }, "Sign in"),
    h("p", { class: "muted" }, "Enter the six-digit code from `atrui passcode` on the machine running Atrui."),
  );
}

function view() {
  const current = route();
  if (current === "/") {
    return [h("h1", { class: "view__title" }, "Workspace"), h("p", { class: "muted" }, "The live feed appears here.")];
  }
  return [h("h1", { class: "view__title" }, routes[current]), h("p", { class: "muted" }, "This view is on its way.")];
}

function main() {
  if (store.state.auth.loginRequired) {
    mount(els.main, loginPanel());
    return;
  }
  mount(els.main, h("section", { class: "view" }, view()));
}

function inspector() {
  mount(els.inspector, h("p", { class: "dim" }, "Nothing is selected."));
}

// ---- composer -----------------------------------------------------------

let input = null;
let sendButton = null;
let toastSlot = null;

async function send() {
  const text = store.state.draft.trim();
  if (!text || !sendButton) return;
  sendButton.disabled = true;
  try {
    const result = await api.say(text, store.state.selectedProject);
    addTurn("you", text);
    addTurn("atrui", result.answer || "Done.");
    store.set({ draft: "", toast: null });
    input.value = "";
    if (result.goal_id) store.set({ selectedGoal: result.goal_id });
  } catch (err) {
    store.set({ toast: err.message });
  } finally {
    sendButton.disabled = false;
  }
}

function composer() {
  input = h("textarea", {
    class: "field composer__input",
    rows: 1,
    placeholder: "Ask anything, or say what to build",
    "aria-label": "Ask anything, or say what to build",
    oninput: (e) => store.set({ draft: e.target.value }),
    onkeydown: (e) => {
      if (e.key === "Enter" && !e.shiftKey) {
        e.preventDefault();
        send();
      }
    },
  });
  sendButton = h("button", { class: "btn btn--primary", type: "button", onclick: send }, "Send");
  toastSlot = h("p", { class: "composer__toast", role: "status", hidden: true });
  mount(
    els.composer,
    toastSlot,
    h("div", { class: "composer__row" }, input, sendButton),
    h("p", { class: "composer__hint dim" }, "Enter sends · Shift+Enter adds a line · / commands · @ files"),
  );
}

function updateToast() {
  if (!toastSlot) return;
  const message = store.state.toast;
  toastSlot.hidden = !message;
  toastSlot.textContent = message || "";
  toastSlot.className = message ? "composer__toast pill pill--bad" : "composer__toast";
}

// ---- wiring -------------------------------------------------------------

function render() {
  preserveFocus(() => {
    updateHeader();
    rail();
    main();
    inspector();
    updateToast();
  });
}

window.addEventListener("hashchange", () => {
  mount(document.getElementById("tabs-slot"), tabs());
  render();
});

composer();
buildHeader();

// The stream writes the picture and nothing else: the draft is the composer's.
api.stream(
  (status) => store.set({ status }),
  (connection) => store.set({ connection }),
);

api
  .get("api/me")
  .then((me) =>
    store.set({
      auth: { role: me.role || "", canSubmit: !!me.can_submit, loginRequired: !!me.login_required, loginOff: !!me.login_off },
    }),
  )
  .catch(() => store.set({ auth: { role: "", canSubmit: false, loginRequired: false, loginOff: true } }));

store.subscribe(render);
