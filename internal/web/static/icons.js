// A small set of line icons, drawn as inline SVG so they take the colour of
// the text around them and need no image files. Each icon is a list of shapes
// in a 24x24 box; nothing here is the Atrui mark (that is logo.svg).

const NS = "http://www.w3.org/2000/svg";

const SHAPES = {
  workspace: [
    ["rect", { x: 3.5, y: 3.5, width: 7, height: 7, rx: 1.5 }],
    ["rect", { x: 13.5, y: 3.5, width: 7, height: 4.5, rx: 1.5 }],
    ["rect", { x: 13.5, y: 11, width: 7, height: 9.5, rx: 1.5 }],
    ["rect", { x: 3.5, y: 13.5, width: 7, height: 7, rx: 1.5 }],
  ],
  swarm: [
    ["circle", { cx: 12, cy: 5, r: 2.2 }],
    ["circle", { cx: 5, cy: 19, r: 2.2 }],
    ["circle", { cx: 19, cy: 19, r: 2.2 }],
    ["path", { d: "M12 7.2v4.3M10.2 13.2 6.4 16.8M13.8 13.2l3.8 3.6" }],
  ],
  spend: [
    ["circle", { cx: 12, cy: 12, r: 8.5 }],
    ["path", { d: "M12 6.5v11M14.7 9.1c-.6-.9-1.6-1.4-2.7-1.4-1.6 0-2.9.9-2.9 2.2 0 1.4 1.1 1.9 2.9 2.3 1.9.4 2.9.9 2.9 2.3 0 1.3-1.3 2.2-2.9 2.2-1.3 0-2.3-.5-2.9-1.6" }],
  ],
  settings: [
    ["path", { d: "M4 7h8M16 7h4M4 17h4M12 17h8" }],
    ["circle", { cx: 14, cy: 7, r: 2.2 }],
    ["circle", { cx: 10, cy: 17, r: 2.2 }],
  ],
  clock: [
    ["circle", { cx: 12, cy: 12, r: 8.5 }],
    ["path", { d: "M12 7.5V12l3 2" }],
  ],
  users: [
    ["circle", { cx: 9, cy: 8.5, r: 3.2 }],
    ["path", { d: "M3 20c0-3.1 2.7-5.2 6-5.2s6 2.1 6 5.2M15.5 5.6a3.2 3.2 0 0 1 0 5.8M17.5 15.2c2.1.7 3.5 2.3 3.5 4.8" }],
  ],
  check: [["path", { d: "M5 12.5l4.5 4.5L19 7" }]],
  alert: [
    ["path", { d: "M12 3.5 21 20H3z" }],
    ["path", { d: "M12 10v4.5M12 17.2v.3" }],
  ],
  send: [["path", { d: "M4 12 20 4l-6.5 16-2.6-6.4zM20 4l-9.1 9.6" }]],
  file: [["path", { d: "M6 3.5h7.5L18 8v12.5H6zM13.5 3.5V8H18" }]],
  replay: [
    ["path", { d: "M4.5 12a7.5 7.5 0 1 0 2.2-5.3" }],
    ["path", { d: "M4.5 4.5v4.7h4.7M10 8.5l5 3.5-5 3.5z" }],
  ],
  ship: [["path", { d: "M12 3.5v11M7.5 10 12 14.5 16.5 10M5 20h14" }]],
  wave: [["path", { d: "M3 13c2-3 4.5-3 6.5 0s4.5 3 6.5 0 3.5-2 5 0" }]],
  dot: [["circle", { cx: 12, cy: 12, r: 2 }]],
  commit: [
    ["circle", { cx: 12, cy: 12, r: 3.5 }],
    ["path", { d: "M3 12h5.5M15.5 12H21" }],
  ],
  cross: [["path", { d: "M6.5 6.5l11 11M17.5 6.5l-11 11" }]],
  search: [
    ["circle", { cx: 11, cy: 11, r: 6.5 }],
    ["path", { d: "M16 16l4.5 4.5" }],
  ],
  close: [["path", { d: "M6.5 6.5l11 11M17.5 6.5l-11 11" }]],
};

// icon builds one icon. size is in pixels; the colour is the text's.
export function icon(name, size = 16) {
  const el = document.createElementNS(NS, "svg");
  el.setAttribute("viewBox", "0 0 24 24");
  el.setAttribute("width", String(size));
  el.setAttribute("height", String(size));
  el.setAttribute("fill", "none");
  el.setAttribute("stroke", "currentColor");
  el.setAttribute("stroke-width", "1.7");
  el.setAttribute("stroke-linecap", "round");
  el.setAttribute("stroke-linejoin", "round");
  el.setAttribute("aria-hidden", "true");
  el.setAttribute("focusable", "false");
  el.classList.add("icon");
  for (const [tag, attrs] of SHAPES[name] || SHAPES.dot) {
    const shape = document.createElementNS(NS, tag);
    for (const [key, value] of Object.entries(attrs)) shape.setAttribute(key, String(value));
    el.appendChild(shape);
  }
  return el;
}
