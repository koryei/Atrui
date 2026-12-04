/* Atrui landing page — the only script on the page.
   It does four small jobs: copy the install line, fetch the star count,
   drive the three preview scenes, and keep the preview honest about motion. */

(() => {
  "use strict";

  const $ = (selector, root = document) => root.querySelector(selector);
  const $$ = (selector, root = document) => Array.from(root.querySelectorAll(selector));
  const reduceMotion = window.matchMedia("(prefers-reduced-motion: reduce)").matches;

  /* ---------------------------------------------------------------------
     Copy the install command
     --------------------------------------------------------------------- */

  const INSTALL_CMD = "go install github.com/koryei/atrui/cmd/atrui@latest";
  const install = $("[data-copy]");
  const copyLabel = $("[data-copy-label]");
  const copyStatus = $("[data-copy-status]");
  let copyTimer = 0;

  async function copyText(text) {
    try {
      if (navigator.clipboard && window.isSecureContext) {
        await navigator.clipboard.writeText(text);
        return true;
      }
    } catch (error) {
      /* The clipboard API can be blocked; the fallback below still works. */
    }

    try {
      const field = document.createElement("textarea");
      field.value = text;
      field.setAttribute("readonly", "");
      field.style.cssText = "position:fixed;top:-1000px;left:-1000px;opacity:0";
      document.body.appendChild(field);
      field.select();
      const copied = document.execCommand("copy");
      field.remove();
      return copied;
    } catch (error) {
      return false;
    }
  }

  if (install) {
    install.addEventListener("click", async () => {
      const copied = await copyText(INSTALL_CMD);
      if (!copied) return;

      install.classList.add("is-copied");
      copyLabel.textContent = "Copied";
      copyStatus.textContent = "Install command copied to clipboard.";

      window.clearTimeout(copyTimer);
      copyTimer = window.setTimeout(() => {
        install.classList.remove("is-copied");
        copyLabel.textContent = "Copy";
        copyStatus.textContent = "";
      }, 1800);
    });
  }

  /* ---------------------------------------------------------------------
     Live star count, cached for half an hour so the API is not hammered
     --------------------------------------------------------------------- */

  const REPO = "koryei/atrui";
  const STAR_CACHE = "atrui:stars:v1";
  const starWrap = $("[data-stars]");
  const starCount = $("[data-star-count]");

  function formatStars(value) {
    if (value >= 10000) return Math.round(value / 1000) + "k";
    if (value >= 1000) return (value / 1000).toFixed(1).replace(/\.0$/, "") + "k";
    return String(value);
  }

  function paintStars(value) {
    if (!starWrap || !starCount) return;
    starWrap.hidden = false;

    if (value === 0) {
      starWrap.classList.add("is-zero");
      starCount.textContent = "";
      return;
    }

    if (reduceMotion) {
      starCount.textContent = formatStars(value);
      return;
    }

    const started = performance.now();
    const duration = 700;

    function tick(now) {
      const progress = Math.min(1, (now - started) / duration);
      const eased = 1 - Math.pow(1 - progress, 3);
      starCount.textContent = formatStars(Math.round(value * eased));
      if (progress < 1) window.requestAnimationFrame(tick);
    }

    window.requestAnimationFrame(tick);
  }

  async function loadStars() {
    try {
      const cached = JSON.parse(window.localStorage.getItem(STAR_CACHE) || "null");
      if (cached && Date.now() - cached.at < 30 * 60 * 1000) {
        paintStars(cached.value);
        return;
      }
    } catch (error) {
      /* Private mode or a full quota: just fetch. */
    }

    try {
      const controller = new AbortController();
      const timeout = window.setTimeout(() => controller.abort(), 4000);
      const response = await fetch("https://api.github.com/repos/" + REPO, {
        headers: { Accept: "application/vnd.github+json" },
        signal: controller.signal,
      });
      window.clearTimeout(timeout);
      if (!response.ok) return;

      const data = await response.json();
      if (typeof data.stargazers_count !== "number") return;

      paintStars(data.stargazers_count);
      try {
        window.localStorage.setItem(
          STAR_CACHE,
          JSON.stringify({ value: data.stargazers_count, at: Date.now() })
        );
      } catch (error) {
        /* Not being able to cache is fine. */
      }
    } catch (error) {
      /* Offline or rate limited: leave the count hidden rather than guess. */
    }
  }

  loadStars();

  /* ---------------------------------------------------------------------
     The preview player
     --------------------------------------------------------------------- */

  const tabs = $$("[data-tab]");
  const panels = $$("[data-panel]");
  const tablist = $(".tabs");
  const windowEl = $("[data-window]");
  const replay = $("[data-replay]");

  const DURATIONS = { 1: 9500, 2: 10000, 3: 9000 };

  let current = 1;
  let auto = !reduceMotion;
  let timers = [];
  let hovering = false;
  let pendingAdvance = false;

  function at(delay, fn) {
    const id = window.setTimeout(fn, delay);
    timers.push(id);
    return id;
  }

  function clearTimers() {
    timers.forEach((id) => window.clearTimeout(id));
    timers = [];
  }

  /* ---- Workspace ------------------------------------------------------ */

  const feed = $("[data-feed]");
  const tasks = $$("[data-task]");
  const goalMeta = $("[data-goal-meta]");
  const goalBar = $("[data-goal-bar]");
  const goal = $(".goal");
  const typed = $("[data-typed]");
  const prompt = $(".prompt");

  const FEED_LINES = [
    { time: "14:02", glyph: "›", tone: "run", text: "Planned 5 tasks" },
    { time: "14:02", glyph: "•", tone: "run", text: "Building “Add the query layer”" },
    { time: "14:03", glyph: "✓", tone: "ok", text: "Tests passed · Committed “Add the query layer”" },
    { time: "14:03", glyph: "•", tone: "run", text: "Building “Dashboard view with CSV export”" },
    { time: "14:04", glyph: "$", tone: "dim", text: "$0.14 spent on “Dashboard view”" },
    { time: "14:04", glyph: "•", tone: "run", text: "Dev-01 editing src/usage/dashboard.tsx" },
    { time: "14:05", glyph: "✓", tone: "ok", text: "PR #128 opened · 41 tests green" },
  ];

  function addFeedLine(line) {
    if (!feed) return;
    const item = document.createElement("li");
    item.dataset.tone = line.tone;

    const time = document.createElement("span");
    time.className = "f-time";
    time.textContent = line.time;

    const glyph = document.createElement("span");
    glyph.className = "f-glyph";
    glyph.textContent = line.glyph;

    const text = document.createElement("span");
    text.className = "f-text";
    text.textContent = line.text;

    item.append(time, glyph, text);
    feed.append(item);

    while (feed.children.length > FEED_LINES.length) {
      feed.firstElementChild.remove();
    }
  }

  function setTask(index, state) {
    if (tasks[index]) tasks[index].dataset.state = state;
  }

  function typeInto(element, text, speed, done) {
    if (!element) return;
    element.textContent = "";
    for (let i = 0; i < text.length; i += 1) {
      at(i * speed, () => {
        element.textContent = text.slice(0, i + 1);
      });
    }
    if (done) at(text.length * speed + 40, done);
  }

  function resetScene1() {
    if (feed) feed.replaceChildren();
    tasks.forEach((task) => {
      task.dataset.state = "queued";
    });
    if (goalMeta) goalMeta.textContent = "planning";
    if (goalBar) goalBar.style.width = "0%";
    if (goal) goal.dataset.state = "planning";
    if (typed) typed.textContent = "";
    if (prompt) prompt.classList.remove("is-sending");
  }

  function finishScene1() {
    if (typed) typed.textContent = "add a usage dashboard with CSV export";
    FEED_LINES.forEach(addFeedLine);
    tasks.forEach((task) => {
      task.dataset.state = "done";
    });
    if (goalMeta) goalMeta.textContent = "shipped";
    if (goalBar) goalBar.style.width = "100%";
    if (goal) goal.dataset.state = "done";
  }

  function playScene1() {
    resetScene1();
    if (reduceMotion) {
      finishScene1();
      return;
    }

    typeInto(typed, "add a usage dashboard with CSV export", 26);

    at(1350, () => prompt && prompt.classList.add("is-sending"));
    at(1550, () => {
      if (prompt) prompt.classList.remove("is-sending");
      if (goalMeta) goalMeta.textContent = "running";
      if (goal) goal.dataset.state = "running";
      addFeedLine(FEED_LINES[0]);
      setTask(0, "done");
      if (goalBar) goalBar.style.width = "18%";
    });
    at(1850, () => {
      setTask(1, "done");
      if (goalBar) goalBar.style.width = "34%";
    });
    at(2150, () => {
      setTask(2, "running");
      addFeedLine(FEED_LINES[1]);
    });
    at(3200, () => {
      addFeedLine(FEED_LINES[2]);
      setTask(2, "done");
      setTask(3, "running");
      if (goalBar) goalBar.style.width = "58%";
    });
    at(4000, () => addFeedLine(FEED_LINES[3]));
    at(4700, () => addFeedLine(FEED_LINES[4]));
    at(5300, () => addFeedLine(FEED_LINES[5]));
    at(6200, () => {
      addFeedLine(FEED_LINES[6]);
      setTask(3, "done");
      setTask(4, "running");
      if (goalBar) goalBar.style.width = "82%";
    });
    at(7100, () => {
      setTask(4, "done");
      if (goalBar) goalBar.style.width = "100%";
      if (goalMeta) goalMeta.textContent = "done";
      if (goal) goal.dataset.state = "done";
    });
    at(7700, () => {
      if (goalMeta) goalMeta.textContent = "shipped";
    });
  }

})();
