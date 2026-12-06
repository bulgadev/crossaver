// Passkeys in the panel: signing in with one, and adding one.
//
// The server renders passkey controls hidden, inside [data-passkey-only].
// This script shows them when the browser supports passkeys, and runs the
// two-step exchange when one is clicked:
//
//   data-passkey="signin"   POST /login/passkey/start, the browser asks
//                           for a passkey, POST /login/passkey
//   data-passkey="add"      POST /passkeys/start, the browser makes one,
//                           POST /passkeys
//
// On the sign-in page the email field also offers saved passkeys in its
// autofill list (conditional mediation), so most people never need the
// button. WebAuthn speaks ArrayBuffers and the server speaks JSON with
// base64url, so most of this file is converting between the two.
(() => {
  "use strict";

  const supported = !!(window.PublicKeyCredential && navigator.credentials);

  const decode = (s) => {
    s = s.replace(/-/g, "+").replace(/_/g, "/");
    const bin = atob(s + "=".repeat((4 - (s.length % 4)) % 4));
    return Uint8Array.from(bin, (c) => c.charCodeAt(0)).buffer;
  };
  const encode = (buf) => {
    let bin = "";
    for (const b of new Uint8Array(buf)) bin += String.fromCharCode(b);
    return btoa(bin).replace(/\+/g, "-").replace(/\//g, "_").replace(/=+$/, "");
  };

  async function post(url, body) {
    const init = { method: "POST", credentials: "same-origin", headers: {} };
    if (body !== undefined) {
      init.headers["Content-Type"] = "application/json";
      init.body = JSON.stringify(body);
    }
    const resp = await fetch(url, init);
    const data = await resp.json().catch(() => ({}));
    if (!resp.ok) throw new ServerError(data.message || "The server answered " + resp.status + ". Try again.");
    return data;
  }

  class ServerError extends Error {}

  // The shape go-webauthn parses: WebAuthn's own toJSON() format, built by
  // hand because not every browser in use has toJSON() yet.
  function credentialJSON(cred) {
    const r = cred.response;
    const out = {
      id: cred.id,
      rawId: encode(cred.rawId),
      type: cred.type,
      clientExtensionResults: cred.getClientExtensionResults(),
      response: { clientDataJSON: encode(r.clientDataJSON) },
    };
    if (cred.authenticatorAttachment) out.authenticatorAttachment = cred.authenticatorAttachment;
    if (r.attestationObject) {
      out.response.attestationObject = encode(r.attestationObject);
      if (r.getTransports) out.response.transports = r.getTransports();
    } else {
      out.response.authenticatorData = encode(r.authenticatorData);
      out.response.signature = encode(r.signature);
      if (r.userHandle) out.response.userHandle = encode(r.userHandle);
    }
    return out;
  }

  function say(el, message) {
    const status = el.closest("[data-passkey-only]")?.querySelector("[data-passkey-status]");
    if (!status) return;
    status.textContent = message || "";
    status.hidden = !message;
  }

  // Why the browser said no, in words. NotAllowedError covers both
  // "cancelled" and "timed out"; browsers don't say which, on purpose.
  function explain(err) {
    if (err instanceof ServerError) return err.message;
    switch (err && err.name) {
      case "NotAllowedError":
        return "No passkey was used. Try again, or use your email.";
      case "InvalidStateError":
        return "This device already has a passkey for your account.";
      case "SecurityError":
        return "This browser won't use passkeys at this address.";
      default:
        return "That didn't work: " + ((err && err.message) || err);
    }
  }

  // Only one passkey request may be open at a time. The autofill request
  // waits in the background, so pressing the button cancels it first.
  let pending = null;

  async function signIn(mediation, next) {
    if (pending) pending.abort();
    const ctrl = (pending = new AbortController());
    const start = await post("/login/passkey/start");
    const pk = start.publicKey;
    pk.challenge = decode(pk.challenge);
    for (const c of pk.allowCredentials || []) c.id = decode(c.id);
    const opts = { publicKey: pk, signal: ctrl.signal };
    if (mediation) opts.mediation = mediation;
    const cred = await navigator.credentials.get(opts);
    if (pending === ctrl) pending = null;
    const q = "?ceremony=" + encodeURIComponent(start.ceremony) + "&next=" + encodeURIComponent(next || "/");
    const done = await post("/login/passkey" + q, credentialJSON(cred));
    location.assign(done.next);
  }

  async function add(next) {
    const start = await post("/passkeys/start");
    const pk = start.publicKey;
    pk.challenge = decode(pk.challenge);
    pk.user.id = decode(pk.user.id);
    for (const c of pk.excludeCredentials || []) c.id = decode(c.id);
    const cred = await navigator.credentials.create({ publicKey: pk });
    const done = await post("/passkeys?ceremony=" + encodeURIComponent(start.ceremony), credentialJSON(cred));
    location.assign(next || done.next);
  }

  document.addEventListener("click", async (e) => {
    const btn = e.target.closest("[data-passkey]");
    if (!btn || !supported || btn.disabled) return;
    say(btn, "");
    btn.disabled = true;
    try {
      if (btn.dataset.passkey === "signin") await signIn(undefined, btn.dataset.next);
      else await add(btn.dataset.next);
    } catch (err) {
      if (err && err.name === "AbortError") return;
      say(btn, explain(err));
    } finally {
      btn.disabled = false;
    }
  });

  async function setUp(root) {
    for (const el of root.querySelectorAll("[data-passkey-only]")) el.hidden = !supported;
    for (const el of root.querySelectorAll("[data-passkey-missing]")) el.hidden = supported;
    if (!supported) {
      // The offer after signing in has nothing to offer here: move on.
      const offer = root.querySelector("[data-passkey-offer]");
      if (offer) location.replace(offer.dataset.passkeyOffer || "/");
      return;
    }

    const field = root.querySelector('input[autocomplete~="webauthn"]');
    if (!field || field.dataset.passkeyReady) return;
    field.dataset.passkeyReady = "1";
    if (!(await PublicKeyCredential.isConditionalMediationAvailable?.())) return;
    const btn = root.querySelector('[data-passkey="signin"]');
    try {
      await signIn("conditional", btn && btn.dataset.next);
    } catch (err) {
      // Cancelling autofill is normal; only the server's answers are news.
      if (btn && err instanceof ServerError) say(btn, err.message);
    }
  }

  document.addEventListener("DOMContentLoaded", () => setUp(document));
  // Pages that htmx swaps in (hx-boost) don't fire DOMContentLoaded.
  document.addEventListener("htmx:afterSettle", (e) => setUp(e.detail.elt || document));
})();
