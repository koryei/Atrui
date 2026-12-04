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

})();
