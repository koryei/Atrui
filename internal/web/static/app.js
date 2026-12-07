// The app shell: a header, three regions that scroll independently, and the
// prompt bar. It is drawn once; a route change or a live update only re-renders
// a region, and the composer is never re-rendered (it holds what a person is
// typing).
import { h, mount } from "./dom.js";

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

function header() {
  const current = route();
  return [
    h(
      "a",
      { class: "brand", href: "#/", "aria-label": "Atrui, back to the workspace" },
      h("img", { src: "static/logo.svg", alt: "", width: 20, height: 20 }),
      h("span", {}, "Atrui"),
    ),
    h(
      "nav",
      { class: "tabs", "aria-label": "Views" },
      Object.entries(routes).map(([path, name]) =>
        h(
          "a",
          { class: path === current ? "tab tab--on" : "tab", href: "#" + path, "aria-current": path === current ? "page" : null },
          name,
        ),
      ),
    ),
    h("span", { class: "header__spacer" }),
    h("span", { class: "pill" }, "All projects"),
    h("span", { class: "pill pill--ok" }, "● live"),
    h("span", { class: "num muted" }, "$0.00 today"),
  ];
}

function rail() {
  mount(els.rail, h("p", { class: "empty dim" }, "No goals yet. Type what you want built below."));
}

function view() {
  const current = route();
  if (current === "/") {
    return [
      h("h1", { class: "view__title" }, "Workspace"),
      h("p", { class: "muted" }, "The live feed appears here."),
    ];
  }
  return [
    h("h1", { class: "view__title" }, routes[current]),
    h("p", { class: "muted" }, "This view is on its way."),
  ];
}

function main() {
  mount(els.main, h("section", { class: "view" }, view()));
}

function inspector() {
  mount(els.inspector, h("p", { class: "dim" }, "Nothing is selected."));
}

// composer is built once. Nothing may re-render it, because it holds a draft.
function composer() {
  const input = h("textarea", {
    class: "field composer__input",
    rows: 1,
    placeholder: "Ask anything, or say what to build",
    "aria-label": "Ask anything, or say what to build",
  });
  const send = h("button", { class: "btn btn--primary", type: "button" }, "Send");
  mount(
    els.composer,
    h("div", { class: "composer__row" }, input, send),
    h("p", { class: "composer__hint dim" }, "Enter sends · Shift+Enter adds a line · / commands · @ files"),
  );
}

function render() {
  mount(els.header, header());
  rail();
  main();
  inspector();
}

window.addEventListener("hashchange", render);
composer();
render();
