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

})();
