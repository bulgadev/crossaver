// Small things the panel needs from the browser.
//
// The server writes absolute times ("today 18:42") in the viewer's
// timezone, which only the browser knows, so keep it in a cookie. The
// first page ever loaded uses the server's zone; every one after, this.
(() => {
  "use strict";
  const tz = Intl.DateTimeFormat().resolvedOptions().timeZone;
  if (!tz) return;
  const cookie = "transaver_tz=" + encodeURIComponent(tz);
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
