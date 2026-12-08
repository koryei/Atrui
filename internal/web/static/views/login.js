// The sign-in screen: one centred panel with a six-cell code field.
//
// The cells are only a picture of the code. The real control is one input laid
// over them, so typing, Backspace, paste and Enter behave the way they do in
// any text field, and a screen reader sees one labelled field, not six.
import { h, mount } from "../dom.js";

const CODE_LENGTH = 6;

// What has been typed survives a re-render of this view (a stream frame can
// re-render it at any moment), so a half-typed code is never lost. It is
// cleared only by a successful sign-in.
let typedCode = "";

// What is happening to the sign-in lives outside one render, because a stream
// frame or a hash change re-renders this view at any moment: a code being
// checked, and a lockout with the moment it ends, must not be forgotten by a
// repaint (which used to allow a second submit and wipe the countdown).
let waiting = false;
let locked = false;
let lockUntil = 0;
let lockSentence = "";
let errorText = "";
let countdownTimer = null;

// ui is the live nodes of the current render. Work that finishes later (a
// sign-in answer, a countdown tick) must talk to these, not to the nodes of
// the render that started it, which may have been replaced since.
let ui = null;

// cleanCode mirrors the server's normalizePasscode: a leading "code:" label
// and anything that is not a digit are dropped, so a pasted "code: 123456"
// or "123 456" both become "123456".
function cleanCode(text) {
  return String(text || "")
    .replace(/^\s*code\s*:\s*/i, "")
    .replace(/\D/g, "")
    .slice(0, CODE_LENGTH);
}

// retryAfter is how long the server said to wait. The error carries its
// sentence and the HTTP status; today the seconds are inside the sentence,
// and a structured field is read first if one ever arrives.
function retryAfter(err) {
  const direct = err && (err.retry_after_seconds ?? err.retryAfterSeconds);
  if (Number.isFinite(direct) && direct > 0) return Math.ceil(direct);
  const match = /(\d+)\s*seconds?/.exec((err && err.message) || "");
  return match ? Number(match[1]) : 60;
}

// countdownText keeps the server's own wording and ticks the number in it.
function countdownText(sentence, seconds) {
  const word = seconds === 1 ? "second" : "seconds";
  if (/\d+\s*seconds?/.test(sentence)) {
    return sentence.replace(/\d+\s*seconds?/, seconds + " " + word);
  }
  return sentence + " Try again in " + seconds + "s.";
}

export function render(el, ctx) {
  if (countdownTimer !== null) {
    clearInterval(countdownTimer);
    countdownTimer = null;
  }

  // Focus the code field on a first render or after a re-render of this view,
  // but never steal it from something else on the page (the header, a sheet).
  const hadFocus = el.contains(document.activeElement) || document.activeElement === document.body;

  const cells = [];
  const cellRow = h("div", { class: "login__cells", "aria-hidden": "true" });
  for (let i = 0; i < CODE_LENGTH; i += 1) {
    const cell = h("span", { class: "login__cell" });
    cells.push(cell);
    cellRow.appendChild(cell);
  }

  const input = h("input", {
    class: "login__input",
    type: "text",
    inputmode: "numeric",
    autocomplete: "one-time-code",
    autocapitalize: "off",
    spellcheck: "false",
    "aria-label": "Six-digit code",
    "aria-describedby": "login-message",
    oninput: onInput,
    onpaste: onPaste,
  });
  // No maxlength: it would cut a pasted "code: 123456" before the label could
  // be cleaned off. The length is enforced after cleaning instead.
  input.value = typedCode;

  const message = h("p", { class: "login__message", id: "login-message", role: "status" });

  const button = h("button", { class: "btn btn--primary login__submit", type: "submit" }, "Sign in");

  const form = h(
    "form",
    { onsubmit: onSubmit },
    h(
      "div",
      { class: "panel login__panel" },
      h("img", { class: "login__mark", src: "static/logo.svg", alt: "Atrui", width: 48, height: 48 }),
      h("h1", { class: "login__title" }, "Enter your code"),
      h("div", { class: "login__code" }, cellRow, input),
      button,
      message,
    ),
  );

  mount(el, h("div", { class: "login" }, form));

  ui = { input, button, message, paintCells, syncButton };
  paintCells();
  syncButton();
  // A re-render while something is happening must show it, not a fresh form.
  if (waiting) button.textContent = "Signing in…";
  if (locked) runCountdown();
  else if (errorText) {
    message.className = "login__message login__message--bad";
    message.textContent = errorText;
  }
  if (hadFocus) input.focus();

  // The cells show the code left to right; the next empty cell is marked so
  // the amber edge says where the next digit will land.
  function paintCells() {
    for (let i = 0; i < CODE_LENGTH; i += 1) {
      const filled = i < typedCode.length;
      cells[i].textContent = filled ? typedCode[i] : "";
      cells[i].className =
        "login__cell" +
        (filled ? " login__cell--filled" : "") +
        (!filled && i === typedCode.length ? " login__cell--next" : "");
    }
  }

  function syncButton() {
    button.disabled = waiting || locked || typedCode.length !== CODE_LENGTH;
  }

  // afterCodeChange refreshes the picture after the code changed by typing or
  // pasting; a lockout message stays put until its countdown is over.
  function afterCodeChange() {
    input.removeAttribute("aria-invalid");
    errorText = "";
    if (!locked && !waiting && message.textContent) {
      message.className = "login__message";
      message.textContent = "";
    }
    paintCells();
    syncButton();
  }

  function onInput() {
    const cleaned = cleanCode(input.value);
    if (input.value !== cleaned) input.value = cleaned;
    typedCode = cleaned;
    afterCodeChange();
  }

  function onPaste(event) {
    const text = event.clipboardData ? event.clipboardData.getData("text") : "";
    const cleaned = cleanCode(text);
    if (!cleaned) return;
    event.preventDefault();
    input.value = cleaned;
    typedCode = cleaned;
    afterCodeChange();
  }

  function onSubmit(event) {
    event.preventDefault();
    signIn();
  }

  async function signIn() {
    const code = cleanCode(input.value);
    if (waiting || locked || code.length !== CODE_LENGTH) return;
    waiting = true;
    syncButton();
    button.textContent = "Signing in…";
    message.className = "login__message";
    message.textContent = "";
    try {
      await ctx.actions.login(code);
      // The app swaps this screen out when the store's auth changes; the view
      // itself never navigates.
      typedCode = "";
    } catch (err) {
      showError(err);
    } finally {
      waiting = false;
      if (ui) {
        ui.button.textContent = "Sign in";
        ui.syncButton();
      }
    }
  }

  function showError(err) {
    const sentence = (err && err.message) || "That did not work.";
    if (err && err.status === 429) {
      startCountdown(retryAfter(err), sentence);
      return;
    }
    if (!ui) return;
    errorText = sentence;
    ui.message.className = "login__message login__message--bad";
    ui.message.textContent = sentence;
    if (err && err.status === 401) {
      // The code is kept so a typo can be fixed rather than retyped.
      ui.input.setAttribute("aria-invalid", "true");
      ui.input.focus();
    }
  }

  function startCountdown(seconds, sentence) {
    locked = true;
    lockUntil = Date.now() + Math.max(1, Math.ceil(seconds)) * 1000;
    lockSentence = sentence;
    runCountdown();
  }

  // runCountdown paints the time left and keeps painting it. It works from the
  // end time, so a re-render resumes the same countdown instead of restarting
  // or losing it.
  function runCountdown() {
    if (countdownTimer !== null) clearInterval(countdownTimer);
    const paint = () => {
      if (!ui) return;
      const left = Math.max(0, Math.ceil((lockUntil - Date.now()) / 1000));
      if (left <= 0) {
        clearInterval(countdownTimer);
        countdownTimer = null;
        locked = false;
        ui.message.className = "login__message";
        ui.message.textContent = "";
        ui.syncButton();
        return;
      }
      ui.message.className = "login__message login__message--warn";
      ui.message.textContent = countdownText(lockSentence, left);
      ui.syncButton();
    };
    paint();
    countdownTimer = setInterval(paint, 250);
  }
}
