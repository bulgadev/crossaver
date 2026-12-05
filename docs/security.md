# Security

transaver is meant to run on a home server for one household. This page
says what it protects, how, and what it doesn't protect yet.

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
| Admin token | the person running the server. Printed once on first start. | SHA-256 |
| Device token (`tsv_...`) | one paired device | SHA-256 |
| Poll secret | a device in the middle of pairing | SHA-256 |

All three are 32 random bytes from the OS's cryptographic random source.
Because they're stored only as hashes, a leaked database doesn't hand out
working tokens. Comparisons are constant-time.

If the admin token is lost, run `transaver-server reset-admin-token` on
the host. It prints a new one and invalidates the old.

A device is removed with **Revoke** on the panel's Devices page. Its token
stops working on the next request, and its profiles and history stay.

## Pairing

Anyone who can reach the server can *start* pairing. Only someone logged
into the panel can approve it. The code shown on the device is not a
secret: it identifies which request to approve. The secret is the poll
secret, which never leaves the device that started the pairing. That's
why a code read off a TV over someone's shoulder is useless, and why the
code alphabet can optimise for readability rather than entropy.

Codes expire after 10 minutes. The token is created when the device polls
after approval, is returned once, and a second poll gets `not_found`.

## The panel

- The admin token goes into an `HttpOnly`, `SameSite=Strict` cookie. It's
  marked `Secure` when the request came over TLS.
- When a browser sends `Origin` (or, failing that, `Referer`) on a
  state-changing request, it must be the panel's own host. This is a
  second lock behind SameSite against cross-site request forgery.
- templ escapes everything it renders. Profile labels and game titles come
  from devices, so they are treated as untrusted text.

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
- Blobs are verified on download: clients hash each file while writing it
  and abort the restore before commit if anything differs.
- Restores are all-or-nothing: a journaled commit on the Switch, a staged
  folder swap elsewhere.
- Acks carry the hash of what was read back from disk, so the server
  never records a device as holding a save it doesn't have.
- History is append-only. Resolving a conflict or restoring an old
  snapshot adds a snapshot, and nothing is deleted.

## Limits

| Limit | Value |
|---|---|
| JSON request body | 4 MiB |
| Blob | 1 GiB |
| Manifest entries | 10,000 |
| Path length | 1024 bytes |
| Console JSON response (client side) | 8 MiB, nesting depth 16 |

## Not covered yet

Be aware of these before exposing a server beyond your home network:

- **No TLS in the server itself.** For PCs and phones, put it behind a
  reverse proxy that terminates TLS (Caddy, nginx), or reach it over a
  VPN such as Tailscale. The console clients speak plain HTTP for now, so
  their tokens and saves cross the local network unencrypted.
- **No rate limiting.** Tokens are long enough that guessing one is
  hopeless, but a client can still flood the server with requests or
  pairing attempts.
- **Blobs are shared server-wide.** Any paired device can fetch any blob
  whose hash it knows, and `HEAD` reveals whether the server holds some
  content. A device only learns hashes from the lines of players its
  profiles are bound to. This is fine for one household, but not a model
  for strangers sharing a server.
- **Saves are stored in the clear** on the server's disk.
