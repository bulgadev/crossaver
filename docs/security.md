# Security

crossaver runs on a home server for one household, or as a shared
service with many accounts. This page says what it protects, how, and
what it doesn't protect yet.

## What's at stake

- **Save data.** It's not secret, but it's precious: a lost 100-hour save
  is the worst thing this project can do. Most of the design is about
  integrity, not confidentiality.
- **The server host.** The server takes uploads and writes files, so it
  must never write outside its data folder.
- **The devices.** A device writes files the server tells it to write, so
  a broken or malicious server must not be able to write outside the
  save's folder.

## Credentials

| Credential | Who holds it | Stored on the server as |
|---|---|---|
| Session token | a signed-in browser, in a cookie | SHA-256 |
| Sign-in link secret | the email sent to someone signing in | SHA-256 |
| Sign-in browser secret | the browser that asked for a sign-in email, in a cookie | SHA-256 |
| Sign-in code (6 digits) | the same email | SHA-256 salted with the browser secret |
| Setup code | the server's log, until setup is done | SHA-256 |
| Password | the account's owner | Argon2id (19 MiB, 2 passes, 16-byte salt) |
| Passkey | a person's device or password manager holds the private key | the public key only |
| Device token (`cxd_...`) | one paired device | SHA-256 |
| Access token (`cxa_...`) | a person's own program, for the public API | SHA-256 |
| Poll secret | a device in the middle of pairing | SHA-256 |

The secrets are 32 random bytes from the OS's cryptographic random
source. Because they're stored only as hashes, a leaked database doesn't
hand out working tokens. Comparisons are constant-time.

A device is removed with **Unlink** on the panel's Devices page. Its
token stops working on the next request, and its profiles and history
stay.

RetroArch's WebDAV endpoint takes only the token of a RetroArch device
made on the panel. Any other device's token gets `403`, so a console or
agent token can't be used to read or write through it.

An access token is limited to its scopes (`saves:read`, `saves:write`,
`devices:read`) and may expire. **Delete** in Settings stops it on the
next request. It can't sign in to the panel, link devices or change
anything but saves. The new token is shown on the page that answers the
form, never in a URL, with `Cache-Control: no-store`. See
[public-api.md](public-api.md).

## Accounts and signing in

Everything belongs to an account: players, devices, and through them
lines, snapshots and blobs. Every query the panel or a device makes is
scoped to the caller's account, and something in another account looks
exactly like something that doesn't exist (404). The tests in
`internal/store/accounts_test.go` try each id-taking operation across
accounts.

**First run.** A server with no owner accepts only `/setup`, and only
with the setup code from its log. So someone who reaches a fresh server
before its owner can't claim it.

**Passwords.** Accounts sign in with an email and password by default.
Passwords must be at least 8 characters and are stored as Argon2id
hashes (19 MiB memory, 2 passes, 16-byte random salt). Failed sign-ins
against an unknown address or an account without a password still run
Argon2id against a dummy hash so timing doesn't reveal which addresses
have passwords. Ten wrong passwords for an address, or thirty from one
network (an IP, or an IPv6 /64), lock password sign-in for 15 minutes.
These counts are kept in memory for at most 10,000 addresses or networks
each; past that the one quiet longest makes room, so a flood of made-up
addresses can't push a real one out uncounted. At most four Argon2id
hashes run at once (76 MiB), so a flood of sign-ins waits its turn
instead of using up the server's memory.

Changing a password asks for the current one and signs out every other
browser. A reset signs out every browser and deletes the account's
access tokens, since whoever knew the old password may have made some.
Either form can also unlink every device.

**Email verification, sign-in and reset.** Emailed links and six-digit
codes are good once, for 15 minutes, and each token is tied to its own
purpose (`login`, `signup`, or `reset`), so a link from one flow is
refused by the others:

- With `CROSSAVER_REGISTRATION=open` and email configured, signing up
  asks only for an address. The password is chosen on the confirmation
  page, with the emailed code or link, and the account is created then,
  so an unconfirmed address never holds an account or affects matching
  a Google or GitHub sign-in. For an address that already has an
  account the page looks the same, and the email only points to sign-in
  and reset, so sign-up can't reveal or change an existing account.
- The **link** works in any browser. Opening it shows a confirmation
  form instead of acting on GET, because some email services fetch every
  link in a message to scan it.
- The **code** works only in the browser that asked for it. That browser
  holds a random secret in a cookie, and the code is checked against that
  request alone. Five wrong codes end the token, link included.
- At most five emails per address per hour across sign-in, sign-up and
  password reset, so the forms can't flood someone's inbox. Each network
  may ask for ten an hour and the whole server sends at most 100, both
  checked before any account is looked up.
- With registration closed, an unknown address gets the same page as a
  known one and no email.
- Emailed links use the configured `CROSSAVER_URL`, never the request's
  `Host` header.

**Passkeys.** A passkey is a key pair made by the person's device; the
server keeps only the public key, so a leaked database can't sign
anyone in. The WebAuthn checks are done by
[go-webauthn](https://github.com/go-webauthn/webauthn), a widely used
library, rather than code of our own. What crossaver adds:

- Passkeys are tied to the domain in `CROSSAVER_URL`, and the browser
  writes the page's origin into what the passkey signs. So a phishing
  site that relays our challenge gets an answer the server rejects.
- Every passkey must verify the user (fingerprint, face, PIN), since it
  is the whole sign-in, not a second factor.
- A sign-in names its passkey and its account (the user handle, 32
  random bytes per account). Both must match what was stored when the
  passkey was added.
- Each challenge is answered once and expires after 5 minutes. They're
  held in memory (at most 10,000 at a time, as starting a sign-in needs
  no account), so restarting the server cancels sign-ins in progress.
  When full, the oldest sign-in makes room, so a flood of sign-in starts
  can't stop someone adding a passkey, and each network may start 30
  sign-ins a minute.
- A security key whose signature counter goes backwards has probably
  been copied, and is refused. Synced passkeys don't count, so this
  never affects them.
- Removing a passkey on the Settings page stops it working at once.
  Passkeys are opt-in and never required to sign in.

**Google and GitHub.** These use the OAuth authorization code flow with
PKCE, written out in `internal/server/oauth.go`:

- The browser carries a random `state` to the provider and back, and it
  must match a cookie set when the sign-in started. So another site
  can't finish a sign-in in your browser and leave you signed in to its
  account.
- The code the provider sends back is only half of what the token
  exchange needs. The other half, the PKCE verifier, stays in that
  cookie, so a code that leaks (from a log or a browser history) is
  useless on its own.
- Who someone is comes from the provider's API, asked server to server
  with the access token, not from anything the browser hands over. So
  there's no ID token signature to get wrong.
- Only an address the provider has verified counts. The first sign-in
  links the provider account to the crossaver account with that address
  (the same proof an emailed link asks for); later ones go by the
  provider's user id.

`crossaver-server login-link` and `crossaver-server reset-password` print
one-time links on the host, for servers without email and for owners
locked out of theirs. Anyone who can run commands on the host already
controls the data.

**Sessions** last 30 days, in an `HttpOnly`, `SameSite=Lax` cookie that's
marked `Secure` when the server is reached over HTTPS. Signing out
deletes the session on the server.

**Deleting an account** is in Settings, and asks for the password if the
account has one. It deletes everything the account owns: players,
devices, save history, sessions, passkeys and tokens. The owner's
account can't be deleted, as the server would go back to first-run
setup. Blobs no other account has are removed from disk by the next
cleanup (see [Storage](#storage)).

## Pairing

Anyone who can reach the server can *start* pairing. Only someone signed
in to the panel can approve it, and the device joins the account that
approved it. The code shown on the device is not a
secret: it identifies which request to approve. The secret is the poll
secret, which never leaves the device that started the pairing. That's
why a code read off a TV over someone's shoulder is useless, and why the
code alphabet can optimise for readability rather than entropy.

Codes expire after 10 minutes. The token is created when the device polls
after approval, is returned once, and a second poll gets `not_found`.

Since starting needs no account, each network may start 20 pairings per
15 minutes, and the server holds at most 10,000 codes waiting for
approval. Starting a pairing clears out expired ones, and pairings
approved but never collected go after a day.

## The panel

- When a browser sends `Origin` (or, failing that, `Referer`) on a
  state-changing request, it must be the panel's own host. This is a
  second lock behind SameSite against cross-site request forgery, and
  the only one on the sign-in forms, which run before there's a session.
- After signing in, the panel only redirects to paths on itself
  (`/devices`, never `//elsewhere`).
- The public API answers any origin (`Access-Control-Allow-Origin: *`),
  which is safe because it reads no cookies: a request carries its own
  token or nothing.
- templ escapes everything it renders. Profile labels and game titles come
  from devices, so they are treated as untrusted text.

## The agent's link page

For self-hosting, the tray's **Use your own server…** serves a page on
`127.0.0.1` for linking the computer to another server. Anything that
can post to it can link the computer to a server of its choosing, and
then receive its saves, so it has three locks:

- it listens on `127.0.0.1` only, on a random port;
- its path has 128 random bits in it, so another page on the machine
  can't guess it;
- it answers only requests whose `Host` is that address (against DNS
  rebinding), and form posts only with that `Origin` (against a form on
  some website).

It also sends a strict Content-Security-Policy, refuses framing, and
stops once the computer is linked. Its referrer policy is `same-origin`,
which keeps the secret path from other sites. `no-referrer` would too,
but under it browsers post the form with `Origin: null`, and the lock
above refuses it. `internal/linkpage` has the code and a test for each
lock.

## Paths

Both sides treat a manifest path as hostile until checked:

- The server validates every manifest it receives (see
  [protocol.md](protocol.md#the-manifest)) and stores blobs only under
  names derived from their hash (`blobs/ab/cd/<sha256>`). A path from a
  device is never used as a file name on the server.
- Clients validate every path the server sends before joining it onto a
  save folder. They reject `..`, empty segments, backslashes, control
  characters and unknown areas. The Go agent checks the joined path again
  to make sure it stays inside the area folder.

## Integrity

- Blobs are verified on upload: the server hashes the body as it arrives
  and refuses it if the hash doesn't match the URL.

## Blobs and accounts

A blob is stored once on disk, whichever accounts upload it. But an
account can only read the blobs it has uploaded itself:

- `HEAD` and `GET` on a blob answer 404 for any blob the device's
  account hasn't uploaded, whether or not another account has. So a hash
  reveals nothing about what other accounts store.
- `PUT` always reads and hashes the whole body, even when the blob is
  already on disk. A correct upload is the proof that earns access;
  knowing the hash isn't enough.
- The `missing` list in a sync answer, and the check before a commit,
  are per account too.
- Blobs are verified on download: clients hash each file while writing it
  and abort the restore before commit if anything differs.
- Restores are all-or-nothing: a journaled commit on the Switch, a staged
  folder swap elsewhere.
- Acks carry the hash of what was read back from disk, so the server
  never records a device as holding a save it doesn't have.
- History is append-only. Resolving a conflict or restoring an old
  snapshot adds a snapshot, and nothing is deleted.

## Storage

Each account may store `CROSSAVER_ACCOUNT_QUOTA` bytes (1 GiB by
default when registration is open, unlimited when closed), counting each
distinct file once across its whole history.
Every way in checks it: blob uploads, uploads in the panel and the
public API, and RetroArch's WebDAV. A full account is refused before its
upload is read (`413`, or `507` over WebDAV), and an upload that would
go past the quota is refused whole, with nothing stored. RetroArch's
non-save files are also capped at 10,000 per player, since empty files
cost no quota.

Every hour the server deletes what nobody can use any more: expired
sessions and pairings, sign-in tokens over a day old, claims on blobs
that no snapshot or RetroArch file uses (an upload whose commit never
came, a file since replaced, a deleted account's), and then the blobs on
disk that nothing claims. Anything touched in the last hour stays, so an
upload waiting for its commit is never removed, and uploading a blob the
server already has counts as touching it. Expired access tokens stay, as
the panel lists them.

## Limits

| Limit | Value |
|---|---|
| JSON request body | 4 MiB |
| Upload in the panel or the public API | 2 GiB, also for a zip once unpacked |
| Blob | 1 GiB |
| Manifest entries | 10,000 |
| Path length | 1024 bytes |
| Console JSON response (client side) | 8 MiB, nesting depth 16 |
| Storage per account | 1 GiB when registration is open, unlimited when closed |
| RetroArch non-save files per player | 10,000 |
| Request headers | 10 seconds to arrive |
| Whole request, and whole response | 5 minutes each |

## Not covered yet

Be aware of these before exposing a server beyond your home network:

- **No TLS in the server itself.** For PCs and phones, put it behind a
  reverse proxy that terminates TLS (Caddy, nginx), or reach it over a
  VPN such as Tailscale. The Switch speaks HTTPS to such a proxy
  ([console-core.md](console-core.md#https)). The Wii U speaks plain
  HTTP for now, so its token and saves cross the local network
  unencrypted.
- **Some rate limiting.** Emails, passwords, codes, passkey sign-ins and
  pairing starts are limited per network. Everything else isn't: tokens
  are long enough that guessing one is hopeless, but a client can still
  flood the server with requests. A public server should sit behind a
  proxy that limits request rates, with `CROSSAVER_TRUST_PROXY` set so
  the per-network limits see the client's address rather than the
  proxy's.
- **Saves are stored in the clear** on the server's disk.
