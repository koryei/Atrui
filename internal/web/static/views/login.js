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

// The lockout countdown, when one is running. A re-render clears it, because
// the new render owns the new message line.
let countdownTimer = null;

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

  let waiting = false;
  let locked = false;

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

  paintCells();
  syncButton();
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
      button.textContent = "Sign in";
      syncButton();
    }
  }

  function showError(err) {
    const sentence = (err && err.message) || "That did not work.";
    if (err && err.status === 429) {
      startCountdown(retryAfter(err), sentence);
      return;
    }
    message.className = "login__message login__message--bad";
    message.textContent = sentence;
    if (err && err.status === 401) {
      // The code is kept so a typo can be fixed rather than retyped.
      input.setAttribute("aria-invalid", "true");
      input.focus();
    }
  }

  function startCountdown(seconds, sentence) {
    locked = true;
    let left = Math.max(1, Math.ceil(seconds));
    const paint = () => {
      message.className = "login__message login__message--warn";
      message.textContent = countdownText(sentence, left);
      syncButton();
    };
    paint();
    countdownTimer = setInterval(() => {
      left -= 1;
      if (left <= 0) {
        clearInterval(countdownTimer);
        countdownTimer = null;
        locked = false;
        message.className = "login__message";
        message.textContent = "";
        syncButton();
        return;
      }
      paint();
    }, 1000);
  }
}
