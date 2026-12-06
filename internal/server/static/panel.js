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
