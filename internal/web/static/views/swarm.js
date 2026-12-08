// The swarm theater: every agent at work, what it is doing, and the map of
// who is talking to whom.
//
// A pure view: it reads ctx.state and draws. Nothing here changes anything.
// The topology map is a port of the behaviour of the old dashboard's map
// (projects side by side, workers grouped under them, the orchestrator at the
// centre, QA and Stage below), rebuilt from nodes instead of an HTML string.

import { arrive, roll } from "../motion.js";
import { h, mount } from "../dom.js";

const SVG_NS = "http://www.w3.org/2000/svg";

// How long a collaboration message keeps its line lit on the map, in ms.
const EDGE_LIFE_MS = 8000;

// ---- formatting ----------------------------------------------------------

function money(usd) {
  return "$" + Number(usd || 0).toFixed(2);
}

function exact(iso) {
  const time = new Date(iso);
  return Number.isNaN(time.getTime()) ? "" : time.toLocaleString();
}

// ago is how long before now an event happened, short, with the exact time in
// the element's title.
function ago(iso) {
  const time = new Date(iso).getTime();
  if (!Number.isFinite(time)) return "";
  const seconds = Math.max(0, Math.round((Date.now() - time) / 1000));
  if (seconds < 45) return "now";
  if (seconds < 3600) return Math.round(seconds / 60) + "m";
  if (seconds < 86400) return Math.round(seconds / 3600) + "h";
  return Math.round(seconds / 86400) + "d";
}

// elapsed is how long an agent has been running, in the short form the
// contract asks for ("42s", "3m", "2h 05m").
function elapsed(agent) {
  const started = new Date(agent.started);
  if (!(started.getFullYear() > 2000)) return "";
  const endedAt = agent.ended && new Date(agent.ended).getFullYear() > 2000 ? new Date(agent.ended).getTime() : Date.now();
  const seconds = Math.max(0, Math.round((endedAt - started.getTime()) / 1000));
  if (seconds < 60) return seconds + "s";
  if (seconds < 3600) return Math.floor(seconds / 60) + "m";
  const minutes = Math.floor((seconds % 3600) / 60);
  return Math.floor(seconds / 3600) + "h " + String(minutes).padStart(2, "0") + "m";
}

function cut(text, length) {
  const value = String(text || "");
  return value.length > length ? value.slice(0, length - 1) + "…" : value;
}

// tail keeps the end of a long path, which is the part that tells files apart.
function tail(text, length) {
  const value = String(text || "");
  return value.length > length ? "…" + value.slice(value.length - length + 1) : value;
}

function lastFile(agent) {
  const stream = agent.stream || [];
  for (let i = stream.length - 1; i >= 0; i--) {
    if (stream[i].kind === "file" && stream[i].path) return stream[i].path;
  }
  return "";
}

const STATE_WORDS = { working: "Working", testing: "Testing", done: "Done", stopped: "Stopped" };
const STATE_MARKS = { working: "●", testing: "●", done: "✓", stopped: "✗" };
const STATE_PILLS = { working: "pill--warn", testing: "pill--warn", done: "pill--ok", stopped: "pill--bad" };

function isRunning(agent) {
  return agent.state === "working" || agent.state === "testing";
}

function statePill(state) {
  const word = STATE_WORDS[state] || state || "Unknown";
  const mark = STATE_MARKS[state] || "●";
  const tone = STATE_PILLS[state] || "";
  return h("span", { class: "pill" + (tone ? " " + tone : "") }, mark + " " + word);
}

// ---- the topology map ----------------------------------------------------
//
// The layout is worked out for the container's width first, then drawn:
// projects sit side by side (wrapping on a narrow screen), each with as many
// columns of workers as fit, so a busy swarm spreads out instead of towering.

const NODE_W = 212;
const NODE_H = 78;
const GAP = 14;
const VGAP = 34;
const PAD = 14;
const GROUP_HEAD = 30;

function roleRank(role) {
  const order = ["dev", "design", "qa"];
  const index = order.indexOf(String(role || "").toLowerCase());
  return index < 0 ? 3 : index;
}

function layoutTopology(agents, width) {
  // 340 is the narrowest viewBox where the QA and Stage boxes still fit side
  // by side; the SVG scales down to the container from there.
  const W = Math.max(width, 340);
  const names = [...new Set(agents.map((a) => a.project || "Project"))].sort();
  const minGroup = NODE_W + 2 * PAD;
  const perRow = Math.max(1, Math.min(names.length || 1, Math.floor((W - GAP) / (minGroup + GAP))));
  const groupMax = (W - 2 * GAP - GAP * (perRow - 1)) / perRow;
  const maxCols = Math.max(1, Math.min(3, Math.floor((groupMax - 2 * PAD + GAP) / (NODE_W + GAP))));

  const orch = { x: W / 2 - 135, y: 14, w: 270, h: 58 };
  let y = orch.y + orch.h + 58;
  const groups = [];
  const nodes = {};
  const byName = {};

  for (let i = 0; i < names.length; i += perRow) {
    const row = names.slice(i, i + perRow).map((name) => {
      const members = agents
        .filter((a) => (a.project || "Project") === name)
        .sort((a, b) => roleRank(a.role) - roleRank(b.role) || new Date(a.started) - new Date(b.started));
      const cols = Math.min(maxCols, members.length);
      return { name, members, cols, w: cols * (NODE_W + GAP) - GAP + 2 * PAD };
    });
    const total = row.reduce((sum, group) => sum + group.w, 0) + GAP * (row.length - 1);
    let gx = (W - total) / 2;
    let rowH = 0;
    for (const group of row) {
      const rows = Math.ceil(group.members.length / group.cols);
      const gh = GROUP_HEAD + rows * (NODE_H + VGAP) - VGAP + PAD;
      group.members.forEach((agent, index) => {
        const node = {
          a: agent,
          x: gx + PAD + (index % group.cols) * (NODE_W + GAP),
          y: y + GROUP_HEAD + Math.floor(index / group.cols) * (NODE_H + VGAP),
          w: NODE_W,
          h: NODE_H,
        };
        nodes[agent.id] = node;
        // Collaboration messages name their ends by display name, ticket or
        // "Worker T-003", so every spelling points at the same node.
        const project = agent.project || "Project";
        if (agent.name) byName[project + "/" + agent.name] = node;
        if (agent.ticket) byName[project + "/" + agent.ticket] = node;
        if (agent.name) byName[project + "/" + String(agent.name).replace(/^Worker /, "")] = node;
      });
      groups.push({ name: group.name, x: gx, y, w: group.w, h: gh });
      rowH = Math.max(rowH, gh);
      gx += group.w + GAP;
    }
    y += rowH + VGAP;
  }

  if (!names.length) y = orch.y + orch.h + 70;
  const bottom = y + 22;
  const qa = { x: W / 2 - 170, y: bottom, w: 150, h: 46 };
  const stage = { x: W / 2 + 20, y: bottom, w: 150, h: 46 };
  return { W, H: bottom + 46 + 44, orch, groups, nodes, byName, qa, stage, hasAgents: names.length > 0 };
}

// anchor is the point on a box's edge where a line to another box starts.
function anchor(from, to) {
  const fx = from.x + from.w / 2;
  const fy = from.y + from.h / 2;
  const tx = to.x + to.w / 2;
  const ty = to.y + to.h / 2;
  if (ty > fy + from.h / 2) return { x: fx, y: from.y + from.h };
  if (ty < fy - from.h / 2) return { x: fx, y: from.y };
  return tx > fx ? { x: from.x + from.w, y: fy } : { x: from.x, y: fy };
}

// curve is a smooth line between two boxes and the point where its label sits.
function curve(from, to) {
  const p = anchor(from, to);
  const q = anchor(to, from);
  const vertical = Math.abs(q.y - p.y) > 24;
  const c1 = vertical ? { x: p.x, y: (p.y + q.y) / 2 } : { x: (p.x + q.x) / 2, y: p.y };
  const c2 = vertical ? { x: q.x, y: (p.y + q.y) / 2 } : { x: (p.x + q.x) / 2, y: q.y };
  // The label rides just before the line reaches its target, where there is
  // room, rather than in the middle where it would sit on top of a box.
  const t = 0.86;
  const u = 1 - t;
  let near = {
    x: u * u * u * p.x + 3 * u * u * t * c1.x + 3 * u * t * t * c2.x + t * t * t * q.x,
    y: u * u * u * p.y + 3 * u * u * t * c1.y + 3 * u * t * t * c2.y + t * t * t * q.y,
  };
  if (vertical) near = { x: q.x, y: q.y };
  else near = { x: (p.x + q.x) / 2, y: p.y + 56 };
  return { d: `M${p.x} ${p.y} C${c1.x} ${c1.y} ${c2.x} ${c2.y} ${q.x} ${q.y}`, mid: near };
}

// activeEdges are the messages sent within the last few seconds, one per pair
// of ends, newest first.
function activeEdges(collab, layout) {
  const now = Date.now();
  const seen = new Set();
  const edges = [];
  const find = (name, project) => {
    if (name === "Orchestrator") return layout.orch;
    if (name === "QA") return layout.qa;
    if (name === "Stage") return layout.stage;
    const projectName = project || "Project";
    return (
      layout.byName[projectName + "/" + name] ||
      layout.byName[projectName + "/" + String(name).replace(/^Worker /, "")] ||
      null
    );
  };
  for (const message of collab) {
    if (now - new Date(message.at).getTime() > EDGE_LIFE_MS) continue;
    const key = message.from + ">" + message.to;
    if (seen.has(key)) continue;
    const from = find(message.from, message.project);
    const to = find(message.to, message.project);
    if (!from || !to || from === to) continue;
    seen.add(key);
    edges.push({ key, a: from, b: to, text: message.text, from: message.from, to: message.to, at: message.at });
    if (edges.length === 6) break;
  }
  return edges;
}

// svg builds one namespaced element. The "text" attribute sets the text, so a
// node is one call.
function svg(tag, attrs, ...children) {
  const node = document.createElementNS(SVG_NS, tag);
  for (const [key, value] of Object.entries(attrs || {})) {
    if (value === null || value === undefined || value === false) continue;
    if (key === "text") node.textContent = value;
    else node.setAttribute(key, value === true ? "" : String(value));
  }
  for (const child of children) if (child != null) node.append(child);
  return node;
}

// How long a dot takes to ride a handoff line, and a work sweep to cross a card.
const PACKET_S = 1.8;
const SWEEP_S = 1.6;

function workerNode(node, pick) {
  const agent = node.a;
  const running = isRunning(agent);
  const stateClass = running ? "working" : agent.state === "done" ? "done" : "stopped";
  const role = String(agent.role || "").toLowerCase();
  const roleClass = ["dev", "design", "qa"].includes(role) ? role : "other";
  const model = cut(agent.model || "model", 16);
  const badgeWidth = Math.max(28, Math.min(node.w - 52, model.length * 6.6 + 14));
  // A path is cut from the front (its end tells files apart); a step is a
  // sentence, so it is cut from the back.
  const filePath = lastFile(agent);
  const file = filePath ? tail(filePath, 29) : cut(agent.step || "", 29);
  const sub = cut(
    [agent.role, STATE_WORDS[agent.state] || agent.state, elapsed(agent), money(agent.cost_usd)].filter(Boolean).join(" · "),
    32,
  );
  const group = svg("g", {
    class: "topo-node topo-node--" + stateClass,
    tabindex: "0",
    role: "button",
    "aria-label":
      (agent.name || "Worker") +
      ", " +
      (STATE_WORDS[agent.state] || agent.state) +
      ", " +
      (agent.role || "worker") +
      ", " +
      (agent.model || "unknown model") +
      ". Go to its card.",
  });
  group.append(
    svg("rect", { class: "topo-node__body", x: node.x, y: node.y, width: node.w, height: node.h, rx: 10 }),
    svg("rect", { class: "topo-node__stripe topo-node__stripe--" + roleClass, x: node.x, y: node.y + 8, width: 4, height: node.h - 16, rx: 2 }),
    svg("circle", { class: "topo-node__dot", cx: node.x + 20, cy: node.y + 20, r: 5 }),
    svg("text", { class: "topo-node__name", x: node.x + 32, y: node.y + 24, text: cut(agent.name || "Worker", 14) }),
    svg("rect", { class: "topo-node__badge-bg", x: node.x + node.w - 14 - badgeWidth, y: node.y + 9, width: badgeWidth, height: 20, rx: 10 }),
    svg("text", { class: "topo-node__badge", x: node.x + node.w - 14 - badgeWidth / 2, y: node.y + 23, "text-anchor": "middle", text: model }),
    svg("text", { class: "topo-node__file", x: node.x + 14, y: node.y + 46, text: file }),
    svg("text", { class: "topo-node__sub num", x: node.x + 14, y: node.y + 65, text: sub }),
  );
  // A running worker carries a short amber line that sweeps along its foot,
  // the "still at it" sign. Its phase comes from the clock, like the dots.
  if (running) {
    const travel = Math.max(0, node.w - 56);
    group.append(
      svg("rect", {
        class: "topo-node__sweep",
        x: node.x + 14,
        y: node.y + node.h - 3,
        width: 28,
        height: 2,
        rx: 1,
        "aria-hidden": "true",
        style: `--travel:${travel}px;animation-delay:-${((Date.now() / 1000) % (SWEEP_S * 2)).toFixed(2)}s`,
      }),
    );
  }
  group.addEventListener("click", () => pick(agent.id));
  group.addEventListener("keydown", (event) => {
    if (event.key === "Enter" || event.key === " ") {
      event.preventDefault();
      pick(agent.id);
    }
  });
  return group;
}

function fixedNode(box, kind, title, sub, label) {
  return svg(
    "g",
    { class: "topo-fixed topo-fixed--" + kind, role: "img", "aria-label": label },
    svg("rect", { class: "topo-fixed__body", x: box.x, y: box.y, width: box.w, height: box.h, rx: 12 }),
    svg("text", {
      class: "topo-fixed__name",
      x: box.x + box.w / 2,
      y: box.y + (sub ? box.h / 2 - 3 : box.h / 2 + 5),
      "text-anchor": "middle",
      text: title,
    }),
    sub
      ? svg("text", { class: "topo-fixed__sub", x: box.x + box.w / 2, y: box.y + box.h / 2 + 14, "text-anchor": "middle", text: sub })
      : null,
  );
}

function orchestratorNode(box, orchestrator) {
  const busy = !!orchestrator.busy;
  const model = orchestrator.model ? " (" + orchestrator.model + ")" : "";
  return svg(
    "g",
    {
      class: "topo-orch" + (busy ? " topo-orch--busy" : ""),
      role: "img",
      "aria-label": "Orchestrator" + (orchestrator.model ? ", " + orchestrator.model : "") + (busy ? ", busy" : ", idle"),
    },
    svg("rect", { class: "topo-orch__body", x: box.x, y: box.y, width: box.w, height: box.h, rx: 14 }),
    svg("circle", { class: "topo-orch__dot", cx: box.x + 24, cy: box.y + box.h / 2, r: 6 }),
    svg("text", { class: "topo-orch__name", x: box.x + 40, y: box.y + 25, text: "Orchestrator" + model }),
    svg("text", {
      class: "topo-orch__sub",
      x: box.x + 40,
      y: box.y + 44,
      text: busy ? "planning and handing out work" : "waiting for work",
    }),
  );
}

function topology(agents, collab, orchestrator, width, pick) {
  const layout = layoutTopology(agents, width);
  const edges = activeEdges(collab, layout);
  const parts = [];

  for (const group of layout.groups) {
    parts.push(svg("rect", { class: "topo-group", x: group.x, y: group.y, width: group.w, height: group.h, rx: 12 }));
    parts.push(svg("text", { class: "topo-group__label", x: group.x + PAD, y: group.y + 20, text: group.name || "Project" }));
  }

  // Faint lines show who answers to whom; lit ones are messages in flight.
  for (const id in layout.nodes) parts.push(svg("path", { class: "topo-edge topo-edge--base", d: curve(layout.orch, layout.nodes[id]).d }));
  parts.push(svg("path", { class: "topo-edge topo-edge--base", d: curve(layout.qa, layout.stage).d }));
  // The map is rebuilt on every stream frame, so each animation's place in its
  // cycle is worked out from the clock (a negative delay), not from when this
  // drawing was made. Otherwise a line would restart its fade every frame and
  // a dot would jump back to the start of its path.
  const now = Date.now();
  for (const edge of edges) {
    const d = curve(edge.a, edge.b).d;
    const age = Math.max(0, (now - new Date(edge.at).getTime()) / 1000);
    parts.push(svg("path", { class: "topo-edge topo-edge--active", d, style: `animation-delay:-${age.toFixed(2)}s` }));
    // Two dots ride each live line, half a lap apart: the message on its way.
    for (const lag of [0, PACKET_S / 2]) {
      const phase = ((now / 1000 + lag) % PACKET_S).toFixed(2);
      parts.push(
        svg("circle", {
          class: "topo-packet",
          r: 3,
          "aria-hidden": "true",
          style: `offset-path:path('${d}');animation-delay:-${phase}s,-${age.toFixed(2)}s`,
        }),
      );
    }
  }

  if (orchestrator.busy) {
    parts.push(
      svg("rect", {
        class: "topo-ring",
        x: layout.orch.x - 4,
        y: layout.orch.y - 4,
        width: layout.orch.w + 8,
        height: layout.orch.h + 8,
        rx: 16,
      }),
    );
  }

  parts.push(orchestratorNode(layout.orch, orchestrator));
  parts.push(fixedNode(layout.qa, "qa", "QA", "checks the work", "QA, checks the work"));
  parts.push(fixedNode(layout.stage, "stage", "Stage", "where passing work lands", "Stage, where passing work lands"));

  if (!layout.hasAgents) {
    parts.push(
      svg("text", {
        class: "topo-empty",
        x: layout.W / 2,
        y: layout.orch.y + layout.orch.h + 40,
        "text-anchor": "middle",
        text: "No agents are running. Send a goal and they appear here.",
      }),
    );
  }

  for (const id in layout.nodes) parts.push(workerNode(layout.nodes[id], pick));

  // Labels are drawn last so they sit on top of every line and box.
  for (const edge of edges) {
    const mid = curve(edge.a, edge.b).mid;
    mid.y -= 17;
    const label = cut(edge.text, 34);
    const boxWidth = label.length * 6.4 + 20;
    parts.push(
      svg(
        "g",
        { class: "topo-label", "aria-hidden": "true" },
        svg("rect", { class: "topo-label__bg", x: mid.x - boxWidth / 2, y: mid.y - 11, width: boxWidth, height: 22, rx: 11 }),
        svg("text", { class: "topo-label__text", x: mid.x, y: mid.y + 4, "text-anchor": "middle", text: label }),
      ),
    );
  }

  return svg(
    "svg",
    {
      class: "topo",
      viewBox: "0 0 " + layout.W + " " + layout.H,
      preserveAspectRatio: "xMidYMin meet",
      role: "group",
      "aria-label": "Swarm topology: the orchestrator above the workers, grouped by project, with QA and Stage below.",
    },
    ...parts,
  );
}

// ---- the agent cards -----------------------------------------------------

function streamLine(entry) {
  const at = h("time", { class: "swarm-stream__at num", datetime: entry.at, title: exact(entry.at) }, ago(entry.at));
  if (entry.kind === "file") {
    return h(
      "li",
      { class: "swarm-stream__line swarm-stream__line--file" },
      at,
      h("span", { class: "swarm-stream__mark", "aria-hidden": "true" }, "▸"),
      h("span", { class: "swarm-stream__path" }, entry.path || entry.text || "file"),
      h(
        "span",
        { class: "swarm-stream__counts num" },
        h("span", { class: "swarm-plus" }, "+" + Number(entry.added || 0)),
        " ",
        h("span", { class: "swarm-minus" }, "−" + Number(entry.removed || 0)),
      ),
    );
  }
  if (entry.kind === "check") {
    const done = !!entry.done;
    const ok = !!entry.ok;
    const line = h(
      "li",
      { class: "swarm-stream__line swarm-stream__line--" + (done ? (ok ? "ok" : "bad") : "check") },
      at,
      h("span", { class: "swarm-stream__mark", "aria-hidden": "true" }, done ? (ok ? "✓" : "✗") : "⟳"),
      h("span", { class: "swarm-stream__text" }, entry.text || "test run"),
    );
    // A failed run's output is raw text, so it stays folded behind Details.
    if (done && !ok && entry.tail) {
      line.append(
        h(
          "details",
          { class: "swarm-stream__details" },
          h("summary", null, "Details"),
          h("pre", { class: "swarm-stream__tail scroll" }, entry.tail),
        ),
      );
    }
    return line;
  }
  return h(
    "li",
    { class: "swarm-stream__line swarm-stream__line--step" },
    at,
    h("span", { class: "swarm-stream__mark", "aria-hidden": "true" }, "·"),
    h("span", { class: "swarm-stream__text" }, entry.text || ""),
  );
}

function agentCard(agent) {
  const meta = [];
  if (agent.project) meta.push(h("span", { class: "swarm-agent__project" }, agent.project));
  if (agent.role) meta.push(h("span", null, agent.role));
  const ran = elapsed(agent);
  if (ran) meta.push(h("time", { class: "swarm-agent__time num", datetime: agent.started, title: "Started " + exact(agent.started) }, ran));
  meta.push(roll(money(agent.cost_usd), "agent-cost-" + agent.id, { class: "swarm-agent__money num", title: "What this run has cost so far" }));
  meta.push(
    h(
      "span",
      { class: "swarm-agent__lines num", title: "Lines added and removed" },
      h("span", { class: "swarm-plus" }, "+" + Number(agent.added || 0)),
      " ",
      h("span", { class: "swarm-minus" }, "−" + Number(agent.removed || 0)),
    ),
  );

  const stream = (agent.stream || []).slice(-6);
  return h(
    "article",
    { class: "swarm-agent panel", tabindex: "-1", "aria-label": (agent.name || "Agent") + ", " + (STATE_WORDS[agent.state] || agent.state || "unknown") },
    h(
      "header",
      { class: "swarm-agent__head" },
      h("span", { class: "swarm-agent__name" }, agent.name || "Agent"),
      statePill(agent.state),
      agent.model ? h("span", { class: "swarm-agent__model" }, agent.model) : null,
    ),
    agent.title ? h("p", { class: "swarm-agent__title" }, agent.title) : null,
    h(
      "p",
      { class: "swarm-agent__meta muted" },
      meta.flatMap((item, index) => (index ? [h("span", { class: "swarm-agent__sep", "aria-hidden": "true" }, "·"), item] : [item])),
    ),
    agent.step ? h("p", { class: "swarm-agent__step" }, agent.step) : null,
    stream.length
      ? h("ol", { class: "swarm-stream", "aria-label": "Recent edits and tests" }, stream.map(streamLine))
      : h("p", { class: "swarm-agent__quiet dim" }, "No edits yet."),
  );
}

function collabItem(message, showProject) {
  return h(
    "li",
    { class: "swarm-collab__item" },
    h("time", { class: "swarm-collab__time num", datetime: message.at, title: exact(message.at) }, ago(message.at)),
    h(
      "div",
      { class: "swarm-collab__body" },
      h(
        "p",
        { class: "swarm-collab__route" },
        h("span", null, message.from || "agent"),
        h("span", { class: "swarm-collab__arrow", "aria-hidden": "true" }, " → "),
        h("span", null, message.to || "agent"),
      ),
      h("p", { class: "swarm-collab__text" }, message.text || ""),
      showProject && message.project ? h("p", { class: "swarm-collab__project dim" }, message.project) : null,
    ),
  );
}

// ---- rendering -----------------------------------------------------------

// keepSized redraws the map when the window changes size. One listener per
// container, and it removes itself once another view has replaced this one.
function keepSized(el, ctx, root) {
  el.__swarmCtx = ctx;
  el.__swarmRoot = root;
  if (el.__swarmResize) return;
  let frame = 0;
  const onResize = () => {
    if (!el.__swarmRoot || !el.contains(el.__swarmRoot)) {
      window.removeEventListener("resize", onResize);
      el.__swarmResize = null;
      return;
    }
    cancelAnimationFrame(frame);
    frame = requestAnimationFrame(() => {
      if (el.__swarmCtx && el.__swarmRoot && el.contains(el.__swarmRoot)) render(el, el.__swarmCtx);
    });
  };
  el.__swarmResize = onResize;
  window.addEventListener("resize", onResize);
}

export function render(el, ctx) {
  const status = ctx.state.status;
  const swarm = (status && status.swarm) || {};
  const orchestrator = swarm.orchestrator || {};
  const selected = ctx.state.selectedProject || "";
  const inProject = (project) => !selected || (project || "") === selected;
  const agents = (swarm.agents || []).filter((agent) => inProject(agent.project));
  const collab = (swarm.collab || []).filter((message) => inProject(message.project));
  const running = agents.filter(isRunning).length;

  // The cards are built first so a click on the map can find its card.
  const cards = new Map();
  const cardList = agents.length
    ? agents.map((agent) => {
        const card = agentCard(agent);
        cards.set(agent.id, card);
        return card;
      })
    : [
        h(
          "p",
          { class: "swarm-empty" },
          h("strong", null, "No agents are working right now."),
          " Send a goal from the Workspace and the workers appear here.",
        ),
      ];

  function pick(id) {
    const card = cards.get(id);
    if (!card) return;
    for (const other of cards.values()) other.classList.toggle("swarm-agent--picked", other === card);
    card.scrollIntoView({ block: "nearest" });
    card.focus();
  }

  const width = Math.max(340, Math.round(el.clientWidth || 900));
  const map = h("div", { class: "swarm__map panel" }, topology(agents, collab, orchestrator, width, pick));

  const several = (swarm.projects || []).length > 1;
  const collabItems = collab
    .slice(0, 60)
    .map((message) => ({ key: [message.at, message.from, message.to, message.text].join("\u0000"), el: collabItem(message, !selected && several) }));
  const collabList = collab.length
    ? h(
        "ol",
        { class: "scroll swarm-collab__list" },
        collabItems.map((item) => item.el),
      )
    : h(
        "p",
        { class: "swarm-empty" },
        "Quiet for now. When agents ask each other for something, or hand work on, it shows up here.",
      );

  const root = h(
    "section",
    { class: "view swarm", "aria-label": "Swarm" },
    h(
      "header",
      { class: "swarm__head" },
      h("h1", { class: "view__title swarm__title" }, "Swarm"),
      h("span", { class: "pill" }, selected || "All projects"),
      running > 0
        ? h("span", { class: "pill pill--warn" }, "● " + running + " working")
        : h("span", { class: "pill" }, "✓ quiet"),
    ),
    map,
    h(
      "div",
      { class: "swarm__columns" },
      h(
        "section",
        { class: "panel swarm__agents", "aria-label": "Agents" },
        h("h2", { class: "swarm__section-title" }, "Agents"),
        h("div", { class: "scroll swarm__agent-list" }, cardList),
      ),
      h(
        "section",
        { class: "panel swarm__collab", "aria-label": "Handoffs" },
        h("h2", { class: "swarm__section-title" }, "Handoffs"),
        collabList,
      ),
    ),
  );

  mount(el, root);
  keepSized(el, ctx, root);
  // A handoff that was not there a moment ago eases in at the top.
  arrive("swarm-collab", collabItems);
}
