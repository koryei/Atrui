// The prompt bar and the conversation above it.
//
// This is the one view that must survive a re-render: the stream can deliver a
// frame at any moment, and a frame that re-created the textarea would eat the
// keystroke in flight. So the field, the button and the boxes are built once
// per container and after that only their contents change. The draft lives in
// the store (written on every input event) and is cleared only after a send
// that succeeded.
//
// "/" opens a short command list and "@" lists the selected project's files.
// Picking a row inserts text into the prompt; it never acts by itself.
//
// The bar has two modes, and the person always picks which:
//   Talk   ask about the project, or pause, retry and skip work. A line in
//          Talk never starts coding, whatever it says.
//   Build  the line is a goal: agents plan it, write code and spend money.
// The mode is shown three ways at once (the switch, the bar's colour and the
// send button's word), so nobody starts paid work by accident.

import { h, mount } from "../dom.js";
import { store } from "../store.js";
import * as api from "../api.js";

// What "/" offers. Each one inserts the command; the prompt bar does the rest
// once the person sends it.
const COMMANDS = [
  { name: "budget", hint: "set a project's daily limit" },
  { name: "share", hint: "invite someone to watch" },
  { name: "projects", hint: "switch project" },
];

// A file list longer than this would hide the prompt it belongs to.
const MAX_FILE_ROWS = 8;

// The conversation is a session thing; past this the oldest quiet goal lines
// are dropped so the list cannot grow without end.
const MAX_NOTES = 20;

// The two modes, in the order the switch shows them.
const MODES = {
  talk: {
    word: "Talk",
    send: "Ask",
    placeholder: "Ask about the project",
    note: "Ask questions, or pause and retry work. Never starts coding.",
  },
  build: {
    word: "Build",
    send: "Build",
    placeholder: "Describe what to build",
    note: "Agents plan this, write the code and spend from the budget.",
  },
};
const MODE_KEY = "atrui.composer.mode";

// savedMode is this viewer's last mode, Talk when there is none (the safe
// one). Browser storage can be missing or refuse, so every read is guarded.
function savedMode() {
  try {
    return localStorage.getItem(MODE_KEY) === "build" ? "build" : "talk";
  } catch {
    return "talk";
  }
}

function saveMode(mode) {
  try {
    localStorage.setItem(MODE_KEY, mode);
  } catch {
    // Remembering the mode is a convenience; the switch still works.
  }
}

// One set of parts per container element. The textarea is in here, which is
// what keeps it alive across renders.
const partsByEl = new WeakMap();

// shorten puts a long goal on one quiet line.
function shorten(text, max) {
  const one = String(text || "")
    .replace(/\s+/g, " ")
    .trim();
  return one.length > max ? one.slice(0, max - 1).trimEnd() + "…" : one;
}

// filePath reads a file entry as a path. The endpoint answers {files: [...]}
// of strings today; an object with a path or name is accepted too.
function filePath(entry) {
  if (typeof entry === "string") return entry;
  if (!entry) return "";
  return entry.path || entry.name || "";
}

// tokenBefore finds the "/" or "@" word the caret is inside, if any. The
// later one wins when a line holds both.
function tokenBefore(input) {
  const caret = input.selectionStart ?? input.value.length;
  const before = input.value.slice(0, caret);
  const command = /(^|\s)\/([^\s]*)$/.exec(before);
  const file = /(^|\s)@([^\s]*)$/.exec(before);
  let token = null;
  if (command) {
    token = { kind: "command", query: command[2], start: command.index + command[1].length };
  }
  if (file) {
    const start = file.index + file[1].length;
    if (!token || start > token.start) token = { kind: "file", query: file[2], start };
  }
  return token;
}

// grow makes the field as tall as its text, up to the height app.css allows.
function grow(input) {
  input.style.height = "auto";
  input.style.height = Math.min(input.scrollHeight || 0, 160) + "px";
}

// build creates the parts for one container. It runs once per container.
function build(el) {
  const conversation = h("div", {
    class: "composer__conversation scroll",
    role: "log",
    "aria-live": "polite",
    "aria-relevant": "additions",
    "aria-label": "Conversation with Atrui",
  });

  const menuNote = h("p", { class: "menu__note dim", hidden: true });
  const menuList = h("ul", {
    class: "menu__list",
    role: "listbox",
    id: "composer-menu",
    "aria-label": "Prompt suggestions",
  });
  const menu = h("div", { class: "composer__menu", hidden: true }, menuNote, menuList);

  // A real label, not aria-label: it names the field for every assistive
  // technology, and the hint under the field is described separately.
  const label = h("label", { class: "sr-only", for: "composer-input" }, "Ask anything, or say what to build");

  const input = h("textarea", {
    class: "field composer__input",
    id: "composer-input",
    rows: 1,
    placeholder: "Ask anything, or say what to build",
    "aria-describedby": "composer-mode-note composer-hint",
    role: "combobox",
    "aria-autocomplete": "list",
    "aria-haspopup": "listbox",
    "aria-expanded": "false",
    "aria-controls": "composer-menu",
    autocomplete: "off",
  });

  const sendButton = h("button", { class: "btn btn--primary composer__send", type: "button" }, "Ask");

  // The switch is a radio group: Tab reaches the chosen mode, the arrow keys
  // change it, and a click does the same.
  const modeButtons = Object.entries(MODES).map(([mode, info]) =>
    h(
      "button",
      {
        class: "composer__mode-option composer__mode-option--" + mode,
        type: "button",
        role: "radio",
        "data-mode": mode,
      },
      h("span", { class: "composer__mode-dot", "aria-hidden": "true" }),
      info.word,
    ),
  );
  const modeGroup = h(
    "div",
    { class: "composer__modes", role: "radiogroup", "aria-label": "What the prompt does" },
    modeButtons,
  );
  const modeNote = h("p", { class: "composer__mode-note", id: "composer-mode-note" });

  const parts = {
    el,
    ctx: null,
    conversation,
    menu,
    menuNote,
    menuList,
    input,
    sendButton,
    modeButtons,
    modeNote,
    mode: savedMode(),
    // null, or { kind: "command" | "file", query, index }
    menuState: null,
    busy: false,
    // Quiet goal lines, kept beside the conversation by time: {at, text}.
    notes: [],
    // What the conversation last showed, so a frame with no new turn does
    // not re-announce the whole log to a screen reader.
    convKey: "",
    // project name -> { files, loading, error }
    fileCache: new Map(),
  };

  input.addEventListener("input", () => onInput(parts));
  input.addEventListener("keydown", (event) => onKeyDown(parts, event));
  input.addEventListener("click", () => updateMenu(parts));
  input.addEventListener("blur", () => closeMenu(parts));
  sendButton.addEventListener("click", () => send(parts));
  for (const button of modeButtons) {
    button.addEventListener("click", () => setMode(parts, button.dataset.mode, false));
  }
  modeGroup.addEventListener("keydown", (event) => {
    if (event.metaKey || event.ctrlKey || event.altKey) return;
    if (!["ArrowLeft", "ArrowRight", "ArrowUp", "ArrowDown"].includes(event.key)) return;
    event.preventDefault();
    setMode(parts, parts.mode === "talk" ? "build" : "talk", true);
  });
  syncMode(parts);

  mount(
    el,
    conversation,
    menu,
    h("div", { class: "composer__top" }, modeGroup, modeNote),
    h("div", { class: "composer__row" }, label, input, sendButton),
    h(
      "p",
      { class: "composer__hint dim", id: "composer-hint" },
      h("kbd", { class: "key" }, "Enter"),
      " sends · ",
      h("kbd", { class: "key" }, "Shift"),
      h("kbd", { class: "key" }, "Enter"),
      " new line · ",
      h("kbd", { class: "key" }, "/"),
      " commands · ",
      h("kbd", { class: "key" }, "@"),
      " files",
    ),
  );
  return parts;
}

// setMode switches the bar. focus moves the keyboard onto the chosen option
// (arrow keys); a click leaves it where the click put it.
function setMode(parts, mode, focus) {
  if (!MODES[mode] || parts.mode === mode) return;
  parts.mode = mode;
  saveMode(mode);
  syncMode(parts);
  if (focus) parts.modeButtons.find((b) => b.dataset.mode === mode)?.focus();
}

// syncMode shows the mode everywhere it is shown: the switch, the note
// under it, the field's placeholder, the bar's colour and the send word.
function syncMode(parts) {
  const info = MODES[parts.mode];
  for (const button of parts.modeButtons) {
    const on = button.dataset.mode === parts.mode;
    button.setAttribute("aria-checked", on ? "true" : "false");
    button.tabIndex = on ? 0 : -1;
  }
  parts.modeNote.textContent = info.note;
  parts.input.placeholder = info.placeholder;
  parts.el.dataset.mode = parts.mode;
  syncSend(parts);
}

// render draws the view into el. The first call builds it; every later call
// updates the conversation, the button and the menu but never the field.
export function render(el, ctx) {
  let parts = partsByEl.get(el);
  if (!parts || !el.contains(parts.input)) {
    parts = build(el);
    partsByEl.set(el, parts);
  }
  parts.ctx = ctx;

  const draft = ctx.state.draft || "";
  // The field keeps what the person typed. A change made elsewhere (a send
  // that cleared the draft) is copied in only while the field is not the one
  // with the keyboard, so a frame can never overwrite a half-typed line.
  if (document.activeElement !== parts.input && parts.input.value !== draft) {
    parts.input.value = draft;
    grow(parts.input);
  }

  renderConversation(parts);
  syncSend(parts);

  if (parts.menuState) {
    if (parts.menuState.kind === "file") ensureFiles(parts);
    renderMenu(parts);
  }
}

// ---- the conversation ---------------------------------------------------

// renderConversation shows the stored turns plus the quiet goal lines, oldest
// first, and stays scrolled to the newest line unless the person scrolled up
// to read something older.
function renderConversation(parts) {
  const turns = (parts.ctx.state.conversation || []).map((turn) => ({
    at: turn.at || 0,
    who: turn.who,
    text: turn.text,
    mode: turn.mode,
  }));
  const notes = parts.notes.map((note) => ({ at: note.at, goal: true, text: note.text }));
  const items = turns.concat(notes).sort((a, b) => a.at - b.at);

  const key = items.map((item) => (item.at || 0) + "|" + (item.who || "goal") + "|" + (item.text || "")).join("\n");
  if (key === parts.convKey) return;
  parts.convKey = key;

  const box = parts.conversation;
  const nearBottom = box.scrollHeight - box.scrollTop - box.clientHeight < 32;
  mount(box, items.map(turnNode));
  if (nearBottom) box.scrollTop = box.scrollHeight;
}

// turnNode is one line: a person's on the right, Atrui's on the left with the
// mark, or a quiet status line with no bubble.
function turnNode(item) {
  if (item.goal) return h("p", { class: "conv__goal" }, h("span", { class: "conv__goal-mark", "aria-hidden": "true" }, "▸"), item.text);
  const you = item.who === "you";
  // A person's line says which mode it was sent in, so the log shows plainly
  // which lines were talk and which asked for code.
  const tag = you && item.mode ? h("span", { class: "conv__tag conv__tag--" + item.mode }, item.mode === "build" ? "Build" : "Talk") : null;
  return h(
    "div",
    { class: "conv__turn " + (you ? "conv__turn--you" : "conv__turn--atrui") },
    you ? null : h("span", { class: "conv__mark", "aria-hidden": "true" }, "◈"),
    tag,
    h("p", { class: "conv__text" }, item.text || ""),
  );
}

// syncSend is the waiting state: disabled and saying so, never a dead button.
function syncSend(parts) {
  parts.sendButton.disabled = parts.busy;
  const info = MODES[parts.mode] || MODES.talk;
  parts.sendButton.textContent = parts.busy ? (parts.mode === "build" ? "Starting…" : "Thinking…") : info.send;
  parts.sendButton.setAttribute("aria-busy", parts.busy ? "true" : "false");
  // The prompt bar's border carries a travelling light while Atrui reads the
  // line, so the wait is visible where the eye already is.
  parts.input.parentElement?.classList.toggle("composer__row--busy", parts.busy);
}

// send hands the line to the shell. The answer comes back as a conversation
// turn through the store, so this view never appends one itself.
async function send(parts) {
  if (parts.busy) return;
  const text = parts.input.value.trim();
  const actions = parts.ctx.actions || {};
  if (!text || typeof actions.say !== "function") return;

  // A "/" command is talk whatever the switch says: it changes settings and
  // never starts coding.
  const mode = text.startsWith("/") ? "talk" : parts.mode;
  const hadFocus = document.activeElement === parts.input;
  parts.busy = true;
  syncSend(parts);
  closeMenu(parts);
  try {
    const result = await actions.say(text, mode);
    // The send succeeded: only now is the draft cleared, and only if nothing
    // was typed after it went out - the field stays editable while the answer
    // is on its way, and those new words are not the ones that were sent.
    if (parts.input.value.trim() === text) {
      store.set({ draft: "" });
      parts.input.value = "";
      grow(parts.input);
    }
    rememberGoal(parts, text, result);
  } catch {
    // The shell turns a failed action into a toast; the draft stays so
    // nothing typed is lost.
  } finally {
    parts.busy = false;
    syncSend(parts);
    if (hadFocus) parts.input.focus();
  }
}

// rememberGoal turns "a goal started" into its quiet line and opens it in the
// rail. The shell reports the goal id; without one there is nothing to say.
function rememberGoal(parts, text, result) {
  const goal = result && (result.goal_id || result.goalId || result.goalID);
  if (!goal) return;
  parts.notes.push({ at: Date.now(), text: "Started building “" + shorten(text, 90) + "”. Its tasks appear in the goal list." });
  if (parts.notes.length > MAX_NOTES) parts.notes.shift();
  const actions = parts.ctx.actions || {};
  if (typeof actions.selectGoal === "function") {
    try {
      actions.selectGoal(goal);
    } catch {
      // Opening the rail is a convenience; it must not fail the send.
    }
  }
}

// ---- typing -------------------------------------------------------------

function onInput(parts) {
  store.set({ draft: parts.input.value });
  grow(parts.input);
  updateMenu(parts);
}

function onKeyDown(parts, event) {
  // An IME is composing a word: Enter belongs to it, not to us.
  if (event.isComposing) return;

  if (parts.menuState) {
    const entries = menuEntries(parts);
    if (event.key === "Escape") {
      event.preventDefault();
      closeMenu(parts);
      return;
    }
    // Only a plain arrow picks in the menu: shift extends a selection and
    // cmd/ctrl/alt move the caret, which belong to the field, not to us.
    if ((event.key === "ArrowDown" || event.key === "ArrowUp") && !event.shiftKey && !event.metaKey && !event.ctrlKey && !event.altKey) {
      if (!entries.length) return;
      event.preventDefault();
      const step = event.key === "ArrowDown" ? 1 : -1;
      parts.menuState.index = (parts.menuState.index + step + entries.length) % entries.length;
      renderMenu(parts);
      return;
    }
    if (event.key === "Enter" && !event.shiftKey) {
      // While a menu is open, Enter belongs to it; with nothing to pick it
      // does nothing rather than sending a half-written "/" or "@" line.
      event.preventDefault();
      const entry = entries[parts.menuState.index];
      if (entry) pick(parts, entry);
      return;
    }
    if (event.key === "Tab" && entries[parts.menuState.index]) {
      event.preventDefault();
      pick(parts, entries[parts.menuState.index]);
      return;
    }
  }

  if (event.key === "Enter" && !event.shiftKey) {
    event.preventDefault();
    send(parts);
  }
}

// ---- the menus ----------------------------------------------------------

function updateMenu(parts) {
  const token = tokenBefore(parts.input);
  if (!token) {
    closeMenu(parts);
    return;
  }
  if (!parts.menuState || parts.menuState.kind !== token.kind) {
    parts.menuState = { kind: token.kind, query: token.query, index: 0 };
    if (token.kind === "file") ensureFiles(parts);
  } else {
    parts.menuState.query = token.query;
    parts.menuState.index = 0;
  }
  renderMenu(parts);
}

function closeMenu(parts) {
  if (!parts.menuState) return;
  parts.menuState = null;
  renderMenu(parts);
}

// menuEntries is what the open menu offers for its current word.
function menuEntries(parts) {
  const menu = parts.menuState;
  if (!menu) return [];
  const query = menu.query.toLowerCase();

  if (menu.kind === "command") {
    return COMMANDS.filter((command) => command.name.startsWith(query)).map((command) => ({
      label: "/" + command.name,
      hint: command.hint,
      insert: "/" + command.name + " ",
    }));
  }

  const project = parts.ctx.state.selectedProject;
  const cached = project ? parts.fileCache.get(project) : null;
  if (!cached || cached.loading || cached.error) return [];
  return cached.files
    .filter((path) => path.toLowerCase().includes(query))
    .slice(0, MAX_FILE_ROWS)
    .map((path) => ({ label: path, hint: "", insert: path + " " }));
}

function renderMenu(parts) {
  const menu = parts.menuState;
  if (!menu) {
    parts.menu.hidden = true;
    parts.input.setAttribute("aria-expanded", "false");
    parts.input.removeAttribute("aria-activedescendant");
    return;
  }

  parts.menu.hidden = false;
  parts.input.setAttribute("aria-expanded", "true");

  const entries = menuEntries(parts);
  if (menu.index >= entries.length) menu.index = Math.max(0, entries.length - 1);

  let note = "";
  if (menu.kind === "file") {
    const project = parts.ctx.state.selectedProject;
    const cached = project ? parts.fileCache.get(project) : null;
    if (!project) note = "Choose a project in the header to list its files.";
    else if (cached && cached.loading) note = "Listing files…";
    else if (cached && cached.error) note = cached.error;
    else if (!entries.length) note = "No file matches.";
  } else if (!entries.length) {
    note = "No command by that name.";
  }
  parts.menuNote.hidden = !note;
  parts.menuNote.textContent = note;

  mount(
    parts.menuList,
    entries.map((entry, index) =>
      h(
        "li",
        {
          id: "composer-menu-" + index,
          class: "menu__row" + (index === menu.index ? " menu__row--on" : ""),
          role: "option",
          "aria-selected": index === menu.index ? "true" : "false",
          // Keep the keyboard in the field while a row is clicked.
          onmousedown: (event) => event.preventDefault(),
          onclick: () => pick(parts, entry),
        },
        h("span", { class: "menu__name" }, entry.label),
        entry.hint ? h("span", { class: "menu__hint dim" }, entry.hint) : null,
      ),
    ),
  );

  if (entries.length) {
    parts.input.setAttribute("aria-activedescendant", "composer-menu-" + menu.index);
  } else {
    parts.input.removeAttribute("aria-activedescendant");
  }
}

// pick replaces the "/" or "@" word with the row's text and puts the caret
// after it, ready for the rest of the line.
function pick(parts, entry) {
  const input = parts.input;
  const caret = input.selectionStart ?? input.value.length;
  const before = input.value.slice(0, caret);
  const token = /(^|\s)([/@])[^\s]*$/.exec(before);
  closeMenu(parts);
  if (!token) return;

  const start = token.index + token[1].length;
  const next = before.slice(0, start) + entry.insert + input.value.slice(caret);
  const caretAfter = start + entry.insert.length;
  input.value = next;
  store.set({ draft: next });
  grow(input);
  input.focus();
  input.setSelectionRange(caretAfter, caretAfter);
}

// ensureFiles reads the selected project's file list once. A project that
// changed gets its own list; a failed read stays readable in the menu.
function ensureFiles(parts) {
  const project = parts.ctx.state.selectedProject;
  if (!project || parts.fileCache.has(project)) return;
  loadFiles(parts, project);
}

async function loadFiles(parts, project) {
  parts.fileCache.set(project, { files: [], loading: true, error: "" });
  renderMenu(parts);
  try {
    const data = await api.get("api/files?project=" + encodeURIComponent(project));
    const files = ((data && data.files) || []).map(filePath).filter(Boolean);
    parts.fileCache.set(project, { files, loading: false, error: "" });
  } catch (err) {
    parts.fileCache.set(project, {
      files: [],
      loading: false,
      error: (err && err.message) || "Could not list the files.",
    });
  }
  if (parts.menuState && parts.menuState.kind === "file" && parts.ctx.state.selectedProject === project) {
    renderMenu(parts);
  }
}
