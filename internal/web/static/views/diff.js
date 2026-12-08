// The inspector: whatever is selected beside the main view, either one change
// read file by file or one block of details text.
//
// The daemon only promises a unified diff, so the parsing lives here. Each file
// folds on its own, and only a file's code ever scrolls sideways: the inspector
// itself stays the width it was given.

import { h, mount, append } from "../dom.js";
import * as api from "../api.js";

// A change can touch thousands of files; the inspector draws the first 400 and
// says how many it left out.
const MAX_FILES = 400;

// ---- reading a unified diff ------------------------------------------------

// unquote undoes the quoting git puts around a path with spaces or escapes.
function unquote(raw) {
  let path = raw.trim();
  if (path.length >= 2 && path.startsWith('"') && path.endsWith('"')) {
    path = path
      .slice(1, -1)
      .replace(/\\(["\\])/g, "$1")
      .replace(/\\t/g, "\t");
  }
  return path;
}

// cleanPath drops the a/ or b/ prefix and the /dev/null placeholder, so the
// header reads the path a person knows.
function cleanPath(raw) {
  const path = unquote(raw);
  if (!path || path === "/dev/null") return "";
  if (path.startsWith("a/") || path.startsWith("b/")) return path.slice(2);
  return path;
}

// quotedToken returns the first "..." token, escapes included.
function quotedToken(text) {
  let escaped = false;
  for (let i = 0; i < text.length; i++) {
    if (escaped) {
      escaped = false;
    } else if (text[i] === "\\") {
      escaped = true;
    } else if (text[i] === '"' && i > 0) {
      return text.slice(0, i + 1);
    }
  }
  return text;
}

// pathFromGitLine reads the path out of "diff --git a/one b/two". The ---/+++
// headers usually refine it; this is what a rename or a binary file has.
function pathFromGitLine(line) {
  const rest = line.slice("diff --git ".length).trim();
  if (rest.startsWith('"')) {
    const first = quotedToken(rest);
    return cleanPath(rest.slice(first.length).trim() || first);
  }
  const split = rest.lastIndexOf(" b/");
  if (split >= 0) return cleanPath(rest.slice(split + 1));
  const space = rest.lastIndexOf(" ");
  return cleanPath(space >= 0 ? rest.slice(space + 1) : rest);
}

// hunkCounts reads "@@ -12,5 +12,7 @@" and says how many old and new lines the
// hunk holds. Following those counts is what keeps a removed line that happens
// to begin "--- " from being mistaken for the next file's header.
function hunkCounts(header) {
  const match = /^@@+ -(\d+)(?:,(\d+))? \+(\d+)(?:,(\d+))? @@/.exec(header);
  if (!match) return null;
  return {
    old: match[2] === undefined ? 1 : Number(match[2]),
    new: match[4] === undefined ? 1 : Number(match[4]),
  };
}

// noteMeta keeps the few header lines that say something a person would want
// to read ("Deleted file.", "Renamed from old.") and drops the plumbing
// (index hashes, similarity scores).
function noteMeta(file, line) {
  if (line.startsWith("new file mode")) {
    file.meta.push("New file.");
  } else if (line.startsWith("deleted file mode")) {
    file.meta.push("Deleted file.");
  } else if (line.startsWith("rename from ")) {
    file.renamedFrom = unquote(line.slice("rename from ".length));
  } else if (line.startsWith("rename to ")) {
    const to = unquote(line.slice("rename to ".length));
    if (to) file.path = to;
    file.meta.push(file.renamedFrom ? "Renamed from " + file.renamedFrom + "." : "Renamed.");
  } else if (line.startsWith("old mode ")) {
    file.oldMode = line.slice("old mode ".length).trim();
  } else if (line.startsWith("new mode ")) {
    const mode = line.slice("new mode ".length).trim();
    file.meta.push(file.oldMode ? "Mode changed from " + file.oldMode + " to " + mode + "." : "Mode " + mode + ".");
  } else if (line.startsWith("Binary files ")) {
    file.meta.push("Binary file: nothing to show as text.");
  }
}

// parseDiff turns unified diff text into one block per file: its path, how many
// lines it added and removed, and every line in order.
function parseDiff(text) {
  const lines = text.replace(/\r\n/g, "\n").split("\n");
  const files = [];
  let file = null;
  let i = 0;

  function open(path) {
    file = { path: path || "unknown", added: 0, removed: 0, lines: [], meta: [], started: false };
    files.push(file);
    return file;
  }

  while (i < lines.length) {
    const line = lines[i];

    if (line.startsWith("diff --git ")) {
      open(pathFromGitLine(line));
      i += 1;
      continue;
    }

    // A plain unified diff has no "diff --git" line; its file starts at the
    // "---" and "+++ " pair. In a git diff the same pair repeats the path of
    // the file already open.
    if (line.startsWith("--- ") && lines[i + 1] !== undefined && lines[i + 1].startsWith("+++ ")) {
      const oldPath = cleanPath(line.slice(4));
      const newPath = cleanPath(lines[i + 1].slice(4));
      if (!file || file.started) open(newPath || oldPath);
      else file.path = newPath || oldPath || file.path;
      file.started = true;
      i += 2;
      continue;
    }

    if (line.startsWith("@@")) {
      if (!file) open("unknown");
      file.lines.push({ kind: "hunk", text: line });
      const counts = hunkCounts(line);
      i += 1;
      if (counts) {
        // Read exactly the lines the hunk header promised.
        let oldLeft = counts.old;
        let newLeft = counts.new;
        while (i < lines.length && (oldLeft > 0 || newLeft > 0)) {
          const body = lines[i];
          if (body.startsWith("diff --git ")) break;
          if (body.startsWith("\\")) {
            // "\ No newline at end of file" is not a line of the file.
            i += 1;
            continue;
          }
          if (body.startsWith("+")) {
            file.added += 1;
            file.lines.push({ kind: "add", text: body });
            newLeft -= 1;
          } else if (body.startsWith("-")) {
            file.removed += 1;
            file.lines.push({ kind: "del", text: body });
            oldLeft -= 1;
          } else {
            file.lines.push({ kind: "ctx", text: body });
            oldLeft -= 1;
            newLeft -= 1;
          }
          i += 1;
        }
      } else {
        // A header this parser does not understand (a combined merge diff,
        // say): take lines until the next file or hunk.
        while (i < lines.length && !lines[i].startsWith("@@") && !lines[i].startsWith("diff --git ")) {
          const body = lines[i];
          if (body.startsWith("+")) {
            file.added += 1;
            file.lines.push({ kind: "add", text: body });
          } else if (body.startsWith("-")) {
            file.removed += 1;
            file.lines.push({ kind: "del", text: body });
          } else {
            file.lines.push({ kind: "ctx", text: body });
          }
          i += 1;
        }
      }
      continue;
    }

    if (file) noteMeta(file, line);
    i += 1;
  }

  return files;
}

// ---- drawing --------------------------------------------------------------

// shown is what is already in the inspector, so a stream frame that changes
// something else does not rebuild it (and lose which files are folded).
let shown = { inspector: null, el: null };

// folded remembers folded files by commit and position, so opening the same
// change again comes back the way it was left.
const folded = new Set();

// changes keeps the last few diffs, so going back to one is instant.
const changes = new Map();
const CACHE_LIMIT = 6;

function isCurrent(inspector, el) {
  if (shown.el !== el) return false;
  if (shown.inspector === inspector) return true;
  return Boolean(
    inspector &&
      shown.inspector &&
      inspector.kind === "diff" &&
      shown.inspector.kind === "diff" &&
      inspector.sha === shown.inspector.sha,
  );
}

// owns says whether what is in the inspector is still this view's. Another
// view (a replay, for one) can take it without this one being called, so the
// remembered inspector alone is not proof.
function owns(el) {
  return Boolean(el && el.querySelector('[data-view="diff"]'));
}

// stillShowing says whether a slow answer is still the one wanted: the
// inspector may have moved to another change, or another view, while it was
// on its way.
function stillShowing(sha) {
  const current = shown.inspector;
  return Boolean(current && current.kind === "diff" && current.sha === sha && owns(shown.el));
}

function remember(sha, text) {
  changes.set(sha, text);
  while (changes.size > CACHE_LIMIT) {
    changes.delete(changes.keys().next().value);
  }
}

function titleOf(sha) {
  return h("h2", { class: "diff__title" }, "Change ", h("span", { class: "diff__sha num" }, sha));
}

function mountNothing(el) {
  mount(
    el,
    h(
      "div",
      { class: "diff__empty", "data-view": "diff" },
      h("p", { class: "diff__empty-title" }, "Nothing is selected."),
      h("p", { class: "diff__empty-hint dim" }, "Open a goal to see its tasks, or a change in the feed to see what it did.")
    )
  );
}

function mountDetails(el, inspector) {
  mount(
    el,
    h(
      "section",
      { class: "diff diff--details", "aria-label": "Details", "data-view": "diff" },
      h("h2", { class: "diff__title" }, inspector.title || "Details"),
      h("pre", { class: "diff__details" }, inspector.text || ""),
    ),
  );
}

function codeLines(file) {
  const code = h("pre", { class: "diff-file__code", tabindex: "0", "aria-label": "Diff of " + file.path });
  for (const meta of file.meta) {
    append(code, [h("span", { class: "diff-line diff-line--meta" }, meta), "\n"]);
  }
  for (const line of file.lines) {
    append(code, [h("span", { class: "diff-line diff-line--" + line.kind }, line.text), "\n"]);
  }
  if (!file.meta.length && !file.lines.length) {
    append(code, [h("span", { class: "diff-line diff-line--meta" }, "No text changes."), "\n"]);
  }
  return code;
}

function fileBlock(sha, index, file) {
  const bodyID = "diff-" + sha + "-" + index;
  const foldKey = sha + "\u0000" + index;
  const isFolded = folded.has(foldKey);
  const chevron = h("span", { class: "diff-file__chevron", "aria-hidden": "true" }, isFolded ? "▸" : "▾");
  const body = h("div", { class: "diff-file__body", id: bodyID, hidden: isFolded }, codeLines(file));
  const head = h(
    "button",
    {
      class: "diff-file__head",
      type: "button",
      "aria-expanded": isFolded ? "false" : "true",
      "aria-controls": bodyID,
    },
    h("span", { class: "diff-file__count diff-file__count--add num" }, "+" + file.added),
    h("span", { class: "diff-file__count diff-file__count--del num" }, "−" + file.removed),
    h("span", { class: "diff-file__path", title: file.path }, file.path),
    chevron,
  );
  head.addEventListener("click", () => {
    const nowFolded = !body.hidden;
    body.hidden = nowFolded;
    chevron.textContent = nowFolded ? "▸" : "▾";
    head.setAttribute("aria-expanded", nowFolded ? "false" : "true");
    if (nowFolded) folded.add(foldKey);
    else folded.delete(foldKey);
  });
  return h("section", { class: "diff-file" }, head, body);
}

function mountDiff(el, sha, text) {
  const files = parseDiff(text);
  if (!files.length) {
    mount(
      el,
      h(
        "section",
        { class: "diff", "aria-label": "Change " + sha, "data-view": "diff" },
        titleOf(sha),
        text.trim()
          ? h("pre", { class: "diff__details" }, text)
          : h("p", { class: "diff__note dim" }, "This change has no text to show."),
      ),
    );
    return;
  }

  const drawn = files.slice(0, MAX_FILES);
  const hidden = files.length - drawn.length;
  mount(
    el,
    h(
      "section",
      { class: "diff", "aria-label": "Change " + sha, "data-view": "diff" },
      titleOf(sha),
      h("div", { class: "diff__files" }, drawn.map((file, index) => fileBlock(sha, index, file))),
      hidden > 0
        ? h(
            "p",
            { class: "diff__hidden dim" },
            "Showing the first " +
              MAX_FILES +
              " files · " +
              hidden +
              " more " +
              (hidden === 1 ? "file is" : "files are") +
              " hidden.",
          )
        : null,
    ),
  );
}

function mountError(el, sha, err) {
  const sentence = err && err.message ? err.message : "That change could not be read.";
  mount(
    el,
    h(
      "section",
      { class: "diff", "aria-label": "Change " + sha, "data-view": "diff" },
      titleOf(sha),
      h("p", { class: "diff__error", role: "alert" }, sentence),
      h("button", { class: "btn", type: "button", onclick: () => loadDiff(el, sha) }, "Try again"),
    ),
  );
}

function loadDiff(el, sha) {
  const cached = changes.get(sha);
  if (cached !== undefined) {
    mountDiff(el, sha, cached);
    return;
  }

  mount(el, h("p", { class: "diff__note dim", role: "status", "data-view": "diff" }, "Reading the change…"));
  api
    .diff(sha)
    .then((text) => {
      remember(sha, text);
      // The answer is kept in the cache even when it arrives too late; it is
      // only drawn when this is still the change on screen.
      if (stillShowing(sha)) mountDiff(shown.el, sha, text);
    })
    .catch((err) => {
      if (stillShowing(sha)) mountError(shown.el, sha, err);
    });
}

// render draws the inspector for the current selection. It is called on every
// store change, so it does nothing when the selection has not moved.
export function render(el, ctx) {
  const inspector = ctx.state.inspector || null;
  if (isCurrent(inspector, el) && el.firstChild && owns(el)) return;
  shown = { inspector, el };

  if (!inspector) {
    mountNothing(el);
  } else if (inspector.kind === "details") {
    mountDetails(el, inspector);
  } else if (inspector.kind === "diff") {
    loadDiff(el, inspector.sha);
  } else {
    mountNothing(el);
  }
}
