/* Atrui landing page — the only script on the page.
   It does four small jobs: copy the install line, fetch the star count,
   drive the three preview scenes, and keep the preview honest about motion. */

(() => {
  "use strict";

  const $ = (selector, root = document) => root.querySelector(selector);
  const $$ = (selector, root = document) => Array.from(root.querySelectorAll(selector));
  const reduceMotion = window.matchMedia("(prefers-reduced-motion: reduce)").matches;

  /* ---------------------------------------------------------------------
     The headline arrives word by word
     --------------------------------------------------------------------- */

  /* Each word is wrapped in its own span so it can rise a beat after the one
     before it. The text and its reading order stay exactly the same; only the
     timing changes. With reduced motion the headline is left as it is. */
  const headline = $("#headline");
  if (headline && !reduceMotion) {
    let index = 0;
    const walker = document.createTreeWalker(headline, NodeFilter.SHOW_TEXT);
    const nodes = [];
    while (walker.nextNode()) nodes.push(walker.currentNode);
    nodes.forEach((node) => {
      const parts = node.textContent.split(/(\s+)/);
      const pieces = parts.map((part) => {
        if (!part || /^\s+$/.test(part)) return document.createTextNode(part);
        const word = document.createElement("span");
        word.className = "w";
        word.style.setProperty("--i", String(index++));
        word.textContent = part;
        return word;
      });
      node.replaceWith(...pieces);
    });
    headline.classList.add("is-split");
  }

  /* ---------------------------------------------------------------------
     Rolling figures
     --------------------------------------------------------------------- */

  /* setFigure shows text in an element whose digits roll, like a mechanical
     counter, from the old value to the new one. The reels are kept between
     calls, so a CSS transition carries each digit to its place; only digits
     that changed move. A screen reader reads the plain text (aria-label).
     With reduced motion, or when the shape of the text changes (00:59 to
     01:00 keeps its shape; $9 to $10 does not), the text is simply set.
     width pads a count with leading zeros that are drawn blank, so 0 can
     roll up to 41 without the figure changing shape. */
  function setFigure(el, text, width = 0) {
    if (!el) return;
    const shown = String(text);
    const value = shown.padStart(width, "0");
    const reels = el.querySelectorAll(".reel");
    const shape = value.replace(/[0-9]/g, "0");
    if (reduceMotion) {
      el.textContent = shown;
      return;
    }
    if (el.dataset.shape !== shape || !reels.length) {
      el.dataset.shape = shape;
      el.replaceChildren();
      el.setAttribute("aria-label", shown);
      for (const ch of value) {
        if (!/[0-9]/.test(ch)) {
          const plain = document.createElement("span");
          plain.setAttribute("aria-hidden", "true");
          plain.textContent = ch;
          el.appendChild(plain);
          continue;
        }
        const col = document.createElement("span");
        col.className = "reel-col";
        col.setAttribute("aria-hidden", "true");
        const reel = document.createElement("span");
        reel.className = "reel";
        reel.textContent = "0123456789";
        reel.style.transform = "translateY(" + -Number(ch) * 10 + "%)";
        col.appendChild(reel);
        el.appendChild(col);
      }
      blankLeadingZeros(el, value.length - shown.length);
      return;
    }
    el.setAttribute("aria-label", shown);
    let i = 0;
    for (const ch of value) {
      if (/[0-9]/.test(ch)) reels[i++].style.transform = "translateY(" + -Number(ch) * 10 + "%)";
    }
    blankLeadingZeros(el, value.length - shown.length);
  }

  function blankLeadingZeros(el, count) {
    el.querySelectorAll(".reel-col").forEach((col, i) => col.classList.toggle("is-blank", i < count));
  }

  /* ---------------------------------------------------------------------
     Copy the install command
     --------------------------------------------------------------------- */

  const INSTALL_CMD = "curl -fsSL https://atrui.tech/install.sh | sh";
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
    { time: "14:02", glyph: "•", tone: "run", text: "Building “Add daily totals query”" },
    { time: "14:03", glyph: "✓", tone: "ok", text: "Tests passed · Committed “Add daily totals query”" },
    { time: "14:03", glyph: "•", tone: "run", text: "Building “Build the dashboard”" },
    { time: "14:04", glyph: "$", tone: "dim", text: "$0.14 spent on “Build the dashboard”" },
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
    if (goalBar) setBar(goalBar, 0);
    if (goal) goal.dataset.state = "planning";
    if (typed) typed.textContent = "";
    if (prompt) prompt.classList.remove("is-sending");
  }

  function finishScene1() {
    if (typed) typed.textContent = "add a usage dashboard";
    FEED_LINES.forEach(addFeedLine);
    tasks.forEach((task) => {
      task.dataset.state = "done";
    });
    if (goalMeta) goalMeta.textContent = "shipped";
    if (goalBar) setBar(goalBar, 100);
    if (goal) goal.dataset.state = "done";
  }

  function playScene1() {
    resetScene1();
    if (reduceMotion) {
      finishScene1();
      return;
    }

    typeInto(typed, "add a usage dashboard", 26);

    at(1350, () => prompt && prompt.classList.add("is-sending"));
    at(1550, () => {
      if (prompt) prompt.classList.remove("is-sending");
      if (goalMeta) goalMeta.textContent = "running";
      if (goal) goal.dataset.state = "running";
      addFeedLine(FEED_LINES[0]);
      setTask(0, "done");
      if (goalBar) setBar(goalBar, 18);
    });
    at(1850, () => {
      setTask(1, "done");
      if (goalBar) setBar(goalBar, 34);
    });
    at(2150, () => {
      setTask(2, "running");
      addFeedLine(FEED_LINES[1]);
    });
    at(3200, () => {
      addFeedLine(FEED_LINES[2]);
      setTask(2, "done");
      setTask(3, "running");
      if (goalBar) setBar(goalBar, 58);
    });
    at(4000, () => addFeedLine(FEED_LINES[3]));
    at(4700, () => addFeedLine(FEED_LINES[4]));
    at(5300, () => addFeedLine(FEED_LINES[5]));
    at(6200, () => {
      addFeedLine(FEED_LINES[6]);
      setTask(3, "done");
      setTask(4, "running");
      if (goalBar) setBar(goalBar, 82);
    });
    at(7100, () => {
      setTask(4, "done");
      if (goalBar) setBar(goalBar, 100);
      if (goalMeta) goalMeta.textContent = "done";
      if (goal) goal.dataset.state = "done";
    });
    at(7700, () => {
      if (goalMeta) goalMeta.textContent = "shipped";
    });
  }

  /* ---- Swarm ---------------------------------------------------------- */

  const agents = {
    orch: $('[data-agent="orch"]'),
    dev: $('[data-agent="dev"]'),
    qa: $('[data-agent="qa"]'),
  };
  const messages = $("[data-msgs]");
  const clock = $("[data-clock]");
  const statCost = $("[data-stat-cost]");
  const statTests = $("[data-stat-tests]");

  const MESSAGES = [
    { from: "Orchestrator", to: "Dev-01", text: "task 2: daily totals query", time: "14:02" },
    { from: "Orchestrator", to: "Dev-01", text: "task 3: build the dashboard", time: "14:02" },
    { from: "Dev-01", to: "QA-01", text: "ready · 3 files", time: "14:03" },
    { from: "QA-01", to: "Dev-01", text: "race in query_test.go:41", time: "14:03" },
    { from: "Dev-01", to: "QA-01", text: "fixed · re-running", time: "14:04" },
    { from: "QA-01", to: "Orchestrator", text: "green · 41 tests", time: "14:04" },
    { from: "Orchestrator", to: "all", text: "commit 8f2c1a", time: "14:05" },
    { from: "Orchestrator", to: "all", text: "PR #128 opened", time: "14:05" },
  ];

  function agentPart(key, part) {
    return agents[key] ? agents[key].querySelector("[data-" + part + "]") : null;
  }

  function setAgent(key, state, activity) {
    if (!agents[key]) return;
    agents[key].dataset.state = state;
    const line = agentPart(key, "act");
    if (line && activity) line.textContent = activity;
  }

  function logAgent(key, text) {
    const log = agentPart(key, "log");
    if (!log) return;
    const line = document.createElement("span");
    line.textContent = text;
    log.append(line);
    while (log.children.length > 2) log.firstElementChild.remove();
  }

  // Progress bars grow with a transform, so a live update never reflows the page.
  function setBar(el, percent) {
    if (el) el.style.transform = "scaleX(" + Math.min(Math.max(percent, 0), 100) / 100 + ")";
  }

  function setAgentBar(key, percent) {
    const bar = agentPart(key, "bar");
    setBar(bar, percent);
  }

  function addMessage(message) {
    if (!messages) return;
    const item = document.createElement("li");
    item.className = "msg";

    const from = document.createElement("span");
    from.className = "m-from";
    from.textContent = message.from;

    const arrow = document.createElement("span");
    arrow.className = "m-arrow";
    arrow.textContent = "→";

    const to = document.createElement("span");
    to.className = "m-to";
    to.textContent = message.to;

    const text = document.createElement("span");
    text.className = "m-text";
    text.textContent = message.text;

    const time = document.createElement("span");
    time.className = "m-time";
    time.textContent = message.time;

    item.append(from, arrow, to, text, time);
    messages.append(item);

    while (messages.children.length > MESSAGES.length) {
      messages.firstElementChild.remove();
    }
  }

  function resetScene2() {
    if (messages) messages.replaceChildren();
    Object.keys(agents).forEach((key) => {
      if (!agents[key]) return;
      agents[key].dataset.state = "idle";
      const log = agentPart(key, "log");
      if (log) log.replaceChildren();
      setAgentBar(key, 0);
    });
    setAgent("orch", "idle", "waiting for a goal");
    setAgent("dev", "idle", "idle");
    setAgent("qa", "idle", "idle");
    setFigure(clock, "00:32");
    setFigure(statCost, "$0.00");
    setFigure(statTests, "0", 2);
  }

  function finishScene2() {
    setAgent("orch", "done", "PR #128 opened");
    setAgent("dev", "done", "committed · +214 −38");
    setAgent("qa", "done", "41 tests · 0 failures");
    logAgent("orch", "read SPEC.md");
    logAgent("orch", "commit 8f2c1a");
    logAgent("dev", "read usage_events");
    logAgent("dev", "edit +6 −2");
    logAgent("qa", "worktree ready");
    logAgent("qa", "PASS 41 tests");
    Object.keys(agents).forEach((key) => setAgentBar(key, 100));
    MESSAGES.forEach(addMessage);
    setFigure(clock, "00:42");
    setFigure(statCost, "$0.42");
    setFigure(statTests, "41", 2);
  }

  function playScene2() {
    resetScene2();
    if (reduceMotion) {
      finishScene2();
      return;
    }

    for (let second = 1; second <= 10; second += 1) {
      at(second * 1000, () => {
        setFigure(clock, "00:" + String(32 + second).padStart(2, "0"));
      });
    }

    at(200, () => {
      setAgent("orch", "active", "splitting goal into 5 tasks");
      logAgent("orch", "read SPEC.md");
      setAgentBar("orch", 30);
    });
    at(900, () => {
      setAgent("dev", "active", "editing src/usage/query.ts");
      logAgent("dev", "read usage_events");
      setAgentBar("dev", 20);
      addMessage(MESSAGES[0]);
    });
    at(1400, () => addMessage(MESSAGES[1]));
    at(1700, () => {
      setAgent("qa", "active", "go test -race ./...");
      logAgent("qa", "worktree ready");
      setAgentBar("qa", 25);
      addMessage(MESSAGES[2]);
    });
    at(2600, () => {
      setAgent("qa", "active", "race in query_test.go:41");
      setAgentBar("qa", 45);
      addMessage(MESSAGES[3]);
    });
    at(3400, () => {
      setAgent("dev", "active", "fixing race in query_test.go");
      logAgent("dev", "edit +6 −2");
      setAgentBar("dev", 60);
      addMessage(MESSAGES[4]);
    });
    at(4500, () => {
      setAgent("qa", "active", "41 tests green");
      logAgent("qa", "PASS 41 tests");
      setAgentBar("qa", 100);
      setFigure(statTests, "41", 2);
      addMessage(MESSAGES[5]);
    });
    at(5400, () => {
      setAgent("orch", "active", "merging worktree → main");
      logAgent("orch", "commit 8f2c1a");
      setAgentBar("orch", 100);
      addMessage(MESSAGES[6]);
    });
    at(6200, () => {
      setAgent("dev", "done", "committed · +214 −38");
      setAgentBar("dev", 100);
      setFigure(statCost, "$0.42");
    });
    at(6800, () => setAgent("qa", "done", "41 tests · 0 failures"));
    at(7400, () => {
      setAgent("orch", "done", "PR #128 opened");
      addMessage(MESSAGES[7]);
    });
  }

  /* ---- Diff & PR ------------------------------------------------------ */

  const diffLines = $$("[data-diff] .dline");
  const testOut = $("[data-test-out]");
  const testCmd = $("[data-test-cmd]");
  const pr = $("[data-pr]");
  const prState = $("[data-pr-state]");

  function testLine(kind, label, detail, time) {
    const line = document.createElement("div");
    line.className = "t-line " + kind;

    if (kind === "ok") {
      const icon = document.createElementNS("http://www.w3.org/2000/svg", "svg");
      const use = document.createElementNS("http://www.w3.org/2000/svg", "use");
      use.setAttribute("href", "#i-check");
      icon.append(use);
      line.append(icon);
    }

    const name = document.createElement("span");
    name.textContent = label;
    line.append(name);

    if (detail) {
      const extra = document.createElement("span");
      extra.className = kind === "ok" ? "t-pkg" : "t-dim";
      extra.textContent = detail;
      line.append(extra);
    }

    if (time) {
      const timing = document.createElement("span");
      timing.className = "t-time";
      timing.textContent = time;
      line.append(timing);
    }

    return line;
  }

  function resetScene3() {
    diffLines.forEach((line) => line.classList.remove("is-in"));
    if (testOut) testOut.replaceChildren();
    if (testCmd) testCmd.textContent = "";
    if (pr) pr.classList.remove("is-in");
    if (prState) prState.textContent = "opening";
  }

  function finishScene3() {
    diffLines.forEach((line) => line.classList.add("is-in"));
    if (testCmd) testCmd.textContent = "go test -race ./...";
    if (testOut) {
      testOut.replaceChildren(
        testLine("ok", "ok", "internal/usage", "1.42s"),
        testLine("pass", "PASS", "41 tests · 0 failures", "")
      );
    }
    if (pr) pr.classList.add("is-in");
    if (prState) prState.textContent = "open";
  }

  function playScene3() {
    resetScene3();
    if (reduceMotion) {
      finishScene3();
      return;
    }

    diffLines.forEach((line, index) => {
      at(150 + index * 55, () => line.classList.add("is-in"));
    });

    at(900, () => typeInto(testCmd, "go test -race ./...", 28));

    at(1600, () => {
      if (!testOut) return;
      const running = document.createElement("div");
      running.className = "t-line";
      const spinner = document.createElement("span");
      spinner.className = "t-spin";
      const label = document.createElement("span");
      label.textContent = "running…";
      running.append(spinner, label);
      testOut.append(running);
    });

    at(2500, () => {
      if (!testOut) return;
      testOut.replaceChildren(
        testLine("ok", "ok", "internal/usage", "1.42s"),
        testLine("pass", "PASS", "41 tests · 0 failures", "")
      );
    });

    at(3200, () => pr && pr.classList.add("is-in"));
    at(3800, () => {
      if (prState) prState.textContent = "open";
    });
  }

  /* ---- Player --------------------------------------------------------- */

  function startScene(number) {
    tabs.forEach((tab) => tab.classList.remove("is-playing"));

    const activeTab = tabs.find((tab) => Number(tab.dataset.tab) === number);
    if (activeTab) {
      activeTab.style.setProperty("--dur", DURATIONS[number] + "ms");
      if (auto) {
        void activeTab.offsetWidth;
        activeTab.classList.add("is-playing");
      }
    }

    if (number === 1) playScene1();
    if (number === 2) playScene2();
    if (number === 3) playScene3();

    if (auto) at(DURATIONS[number], onSceneEnd);
  }

  function show(number, restart = true) {
    current = number;

    tabs.forEach((tab) => {
      const selected = Number(tab.dataset.tab) === number;
      tab.setAttribute("aria-selected", selected ? "true" : "false");
      tab.tabIndex = selected ? 0 : -1;
      tab.classList.toggle("is-active", selected);
    });

    panels.forEach((panel) => {
      panel.classList.toggle("is-active", Number(panel.dataset.panel) === number);
    });

    clearTimers();
    if (restart) startScene(number);
  }

  function nextScene() {
    pendingAdvance = false;
    show(current === 3 ? 1 : current + 1);
  }

  function onSceneEnd() {
    if (!auto) return;
    if (hovering || document.hidden) {
      pendingAdvance = true;
      return;
    }
    nextScene();
  }

  tabs.forEach((tab) => {
    tab.addEventListener("click", () => {
      auto = false;
      show(Number(tab.dataset.tab));
    });
  });

  if (tablist) {
    tablist.addEventListener("keydown", (event) => {
      if (event.key !== "ArrowRight" && event.key !== "ArrowLeft") return;
      event.preventDefault();

      const index = tabs.findIndex((tab) => Number(tab.dataset.tab) === current);
      const direction = event.key === "ArrowRight" ? 1 : -1;
      const nextIndex = (index + direction + tabs.length) % tabs.length;

      auto = false;
      show(Number(tabs[nextIndex].dataset.tab));
      tabs[nextIndex].focus();
    });
  }

  document.addEventListener("keydown", (event) => {
    if (event.metaKey || event.ctrlKey || event.altKey) return;
    if (event.target.closest("input, textarea, select, [contenteditable]")) return;
    if (event.key !== "1" && event.key !== "2" && event.key !== "3") return;

    auto = false;
    show(Number(event.key));
  });

  if (replay) {
    replay.addEventListener("click", () => {
      auto = true;
      show(current);
      replay.classList.remove("is-spinning");
      void replay.offsetWidth;
      replay.classList.add("is-spinning");
    });
  }

  if (windowEl) {
    windowEl.addEventListener("pointerenter", () => {
      hovering = true;
    });

    windowEl.addEventListener("pointerleave", () => {
      hovering = false;
      if (pendingAdvance) at(600, nextScene);
    });

    if (window.matchMedia("(hover: hover)").matches) {
      let frame = 0;
      windowEl.addEventListener("pointermove", (event) => {
        if (frame) return;
        frame = window.requestAnimationFrame(() => {
          const box = windowEl.getBoundingClientRect();
          windowEl.style.setProperty("--mx", ((event.clientX - box.left) / box.width) * 100 + "%");
          windowEl.style.setProperty("--my", ((event.clientY - box.top) / box.height) * 100 + "%");
          frame = 0;
        });
      });
    }
  }

  document.addEventListener("visibilitychange", () => {
    if (!document.hidden && pendingAdvance) nextScene();
  });

  /* Start with the finished picture in every hidden panel, then play. */
  resetScene2();
  resetScene3();
  show(1);
})();
