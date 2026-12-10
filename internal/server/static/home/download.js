// Shows the "Download for …" button that fits the visitor's system. Without
// JavaScript, the cards below still list every file.
(function () {
  var ua = navigator.userAgent, os = null;
  var touch = navigator.maxTouchPoints > 1;
  if (/Windows/.test(ua)) os = "windows";
  else if (/Android/.test(ua)) os = "android";
  else if (/iPhone|iPad/.test(ua)) os = null;
  else if (/Macintosh|Mac OS X/.test(ua)) os = touch ? null : "mac";
  else if (/Linux|X11/.test(ua)) os = /aarch64|arm64/.test(ua) ? "linux-arm64" : "linux";
  var button = os && document.querySelector('[data-os="' + os + '"]');
  if (button) button.hidden = false;
})();
