// Small DOM helpers.
//
// Everything is built from nodes and text, never from an HTML string, so text
// that came from the server can never become markup. That is why there is no
// escape() here: there is no place a string is interpolated into HTML.

// isNodeLike says whether a value is already something append() accepts.
function isNodeLike(value) {
  return value instanceof Node || typeof value === "string" || typeof value === "number";
}

// h builds one element: h("div", { class: "panel" }, "text", child).
// The attrs argument may be left out: h("span", "text").
export function h(tag, attrs, ...children) {
  if (attrs instanceof Node || typeof attrs === "string" || typeof attrs === "number" || Array.isArray(attrs)) {
    children.unshift(attrs);
    attrs = {};
  }
  const el = document.createElement(tag);
  for (const [key, value] of Object.entries(attrs || {})) {
    if (value === null || value === undefined || value === false) continue;
    if (key === "class") el.className = value;
    else if (key === "dataset") Object.assign(el.dataset, value);
    else if (key.startsWith("on") && typeof value === "function") el.addEventListener(key.slice(2).toLowerCase(), value);
    else if (value === true) el.setAttribute(key, "");
    else el.setAttribute(key, String(value));
  }
  append(el, children);
  return el;
}

// append adds children of any shape: one node, a string, a number, or a
// nested array of them. null, undefined and false are skipped, so a
// conditional child reads cleanly.
export function append(parent, children) {
  // A single child is the common case, and it is not iterable: without this
  // a bare node threw "children is not iterable".
  for (const child of Array.isArray(children) ? children : [children]) {
    if (child === null || child === undefined || child === false) continue;
    if (Array.isArray(child)) append(parent, child);
    else if (child instanceof Node) parent.appendChild(child);
    else parent.appendChild(document.createTextNode(String(child)));
  }
  return parent;
}

// mount replaces an element's contents. An empty mount means "nothing here".
export function mount(el, ...children) {
  el.replaceChildren();
  append(el, children);
  return el;
}

// preserveFocus runs update() and then puts the keyboard back where it was, so
// a re-render never pulls the caret out of a field someone is typing in.
export function preserveFocus(update) {
  const active = document.activeElement;
  const start = active && "selectionStart" in active ? active.selectionStart : null;
  const end = active && "selectionEnd" in active ? active.selectionEnd : null;
  update();
  // Only put the keyboard back when the update really moved it. Calling
  // focus() on the element that is already focused still runs Chrome's whole
  // focus update sequence, and that was most of a stream frame's cost.
  if (active && document.contains(active) && document.activeElement !== active) {
    active.focus();
    if (start !== null && end !== null) active.setSelectionRange(start, end);
  }
}
