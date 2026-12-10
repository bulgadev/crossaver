// Small things the panel needs from the browser.
//
// The server writes absolute times ("today 18:42") in the viewer's
// timezone, which only the browser knows, so keep it in a cookie. The
// first page ever loaded uses the server's zone; every one after, this.
(() => {
  "use strict";
  const tz = Intl.DateTimeFormat().resolvedOptions().timeZone;
  if (!tz) return;
  const cookie = "crossaver_tz=" + encodeURIComponent(tz);
  if (!document.cookie.split("; ").includes(cookie)) {
    document.cookie = cookie + "; path=/; max-age=31536000; samesite=lax";
  }
})();

// Upload pages: choosing a zip or a folder sends it straight away (the
// form has a button only without JavaScript). Listening on the document
// keeps this working on pages htmx swaps in.
(() => {
  "use strict";
  document.addEventListener("change", (e) => {
    const form = e.target.closest("form[data-upload]");
    if (!form || !e.target.files || e.target.files.length === 0) return;
    const section = form.closest("section");
    section.querySelectorAll("form[data-upload]").forEach((f) => (f.hidden = true));
    section.querySelectorAll(".problem").forEach((p) => (p.hidden = true));
    section.querySelector(".uploading").hidden = false;
    form.submit();
  });
})();

// Copy buttons: data-copy names the element whose text to copy. They're
// hidden until this runs, as they can't work without it.
(() => {
  "use strict";
  const show = () => document.querySelectorAll("[data-copy]").forEach((b) => (b.hidden = !navigator.clipboard));
  document.addEventListener("DOMContentLoaded", show);
  document.addEventListener("htmx:load", show);
  document.addEventListener("click", async (e) => {
    const button = e.target.closest("[data-copy]");
    if (!button) return;
    const text = document.getElementById(button.dataset.copy).textContent.trim();
    try {
      await navigator.clipboard.writeText(text);
      button.textContent = "Copied";
    } catch {
      button.textContent = "Couldn't copy; select it instead";
    }
  });
})();

// Show/hide buttons on password fields. Hidden without JavaScript.
(() => {
  "use strict";
  const show = () => document.querySelectorAll("[data-password-toggle]").forEach((b) => (b.hidden = false));
  document.addEventListener("DOMContentLoaded", show);
  document.addEventListener("htmx:load", show);
  document.addEventListener("click", (e) => {
    const button = e.target.closest("[data-password-toggle]");
    if (!button) return;
    const input = document.getElementById(button.dataset.passwordToggle);
    if (!input) return;
    const revealed = input.type === "password";
    input.type = revealed ? "text" : "password";
    button.textContent = revealed ? "Hide" : "Show";
    button.setAttribute("aria-pressed", revealed ? "true" : "false");
  });
})();
