# Proposal: hosted, web-first, every desktop

Status: **agreed 2026-12-06, being built.** Decisions: Apache-2.0, the
plain utility look ([design.md](design.md)), sign-in by email link,
passkeys, and Google and GitHub, accounts first.

Done so far: accounts, per-account blobs, email sign-in, first-run
setup, the `/link` page, passkeys, Google and GitHub sign-in (see
[security.md](security.md#accounts-and-signing-in)); the panel in the
plain utility look, with the choice box and Undo; the installable web
app; uploading a save, and "Download for" JKSV, Eden and Cemu;
renaming devices; the public API with access tokens and an OpenAPI
reference ([public-api.md](public-api.md)); the agent's tray, start at
login, linking from the browser, and syncing when an emulator closes
([pc-agent.md](pc-agent.md#the-tray)); release builds for Windows,
macOS and Linux, and the server image ([releasing.md](releasing.md));
HTTPS on the Switch, untested on hardware
([console-core.md](console-core.md#https)).

Based on [research/ux.md](research/ux.md),
[research/desktop.md](research/desktop.md) and
[research/hosting.md](research/hosting.md).

## What changes

Until now, transaver was a server one household runs, with clients doing
the work and a panel for admin tasks. The new goals are:

1. **A hosted service** anyone can sign up to, with self-hosting still
   available.
2. **The browser as a full client.** With only the panel, you can move
   saves in and out, resolve conflicts and restore history, from a phone
   or any computer.
3. **A desktop agent** that feels at home on Linux, macOS and Windows.
4. **A public API**, so other sites can read and write saves with the
   user's permission.

The sync rule, the manifest, the device protocol and the console core
don't change. They are the solid part. What changes is everything around
them: who owns data, how people get in, and what the panel can do.

## Accounts and tenancy

```
account ─┬─ players (a person: "Ana", "Leo")
         ├─ devices (a Switch, a PC agent, a browser upload counts as "web")
         ├─ lines   (one per player and game, as today)
         └─ access tokens (devices, personal tokens, later OAuth apps)
```

- **Login**: email with a one-time link or code, Google or GitHub. A
  passkey is offered right after an email sign-in; once added, the
  browser suggests it in the email field, so signing in is one tap. No
  passwords.
- **Self-host**: on the first visit to an empty server, you create the
  owner account. Registration is closed unless the owner opens it.
- **Blobs are scoped to accounts.** A device can fetch a blob only if a
  snapshot in its own account refers to it. This closes the
  "know-the-hash" gap in [security.md](security.md). Dedup in storage
  stays, but the API can't reveal it.
- **One binary, configured.** The hosted service is the same server with
  `TRANSAVER_REGISTRATION=open`, email, and later quotas and S3
  storage. There's no separate mode switch.

## The panel

Organised around the five moments in [research/ux.md](research/ux.md),
not around database tables.

**Games** (home). A list of games, with cover art if available, the last
device it was played on, and a state:

- in sync
- a conflict waiting for a decision (shown at the top until resolved)
- a device that hasn't synced in a while

**A game.** The main page:

- A **timeline** of snapshots in plain words: "Switch · 14 KB changed ·
  played about 40 min after the last sync". Each snapshot has
  *Download for…* and *Make this the current save*.
- The **conflict card**, when there is one: both sides with device,
  time, what changed, and one choice. Choosing applies immediately, with
  **Undo**.
- **Upload**: a zip or a folder. The panel detects the layout (JKSV,
  Eden, Ryujinx, Cemu, SaveMii, a plain folder) and makes it the current
  save, with Undo instead of a preview. (Built, see
  [transfer.md](transfer.md). It skips the sync rule on purpose: the person
  is looking at the current save when they replace it.)
- **Devices** that have this game, and whether they're up to date.

**Link a device** (`/link`):

- The console shows a QR code and a short code.
- Scanning the QR code opens `/link?code=…` with the code already filled
  in. (Built: the server's `link_url`, the page, and the agent opening
  it. Still to do: drawing the QR code on the Switch, which needs a
  pixel-level screen instead of the text console.) If you're not logged in, you log in first and come back to the
  same page. Then it's one tap.
- The console continues by itself.

**Devices**: rename a device, assign emulator profiles to players,
revoke a device.

**Settings**: account, passkeys, access tokens, export everything, and
delete the account.

Mobile layout from the start: one column, touch targets of at least
44 px, and an installable web app (manifest and icon), so "open the
panel" is one tap from a phone's home screen.

**Stack.** Keep server-rendered templ with htmx, and add small,
dependency-free JS modules where the browser has to do work:

- unzip and hash files locally, so only changed files upload (not done
  yet: the server unpacks and hashes, which is fine at save sizes);
- drag and drop;
- QR code rendering.

This keeps pages fast on cheap phones and avoids a frontend build
pipeline. The public API means a separate frontend could be built later
without changing the server.

## Public API

`/api/v1` stays the device protocol. A new `/api/public/v1` is for people
and apps:

- **Auth**: personal access tokens with scopes (`saves:read`,
  `saves:write`, `devices:read`) and an optional expiry. OAuth apps come
  later.
- **Resources**: `games`, `games/{id}/snapshots`,
  `snapshots/{id}/download?format=…` (the formats each game lists), and
  `games/{id}/upload` (a zip plus `base` = the snapshot it was built
  from).
- **Uploads check their base.** If `base` isn't the current head, the
  upload is refused with `409`, not stored as an overwrite. (Built that
  way instead of opening a conflict: a program can handle a refusal,
  and a conflict would wait for a person. See
  [public-api.md](public-api.md#uploading).)
- An OpenAPI document generates the reference docs. Webhooks
  (`snapshot.created`, `conflict.opened`) come later.

## Desktop agent

One `transaver` binary per OS, as in
[research/desktop.md](research/desktop.md):

- A tray or menu-bar icon: status, Sync now, Pause, Open panel.
- Notifications only for conflicts and errors.
- Start at login (Run key, LaunchAgent or XDG autostart), turned on
  when the computer is linked.
- Sync on emulator exit. Watching save folders was dropped: saves only
  change while an emulator runs, and then the agent waits anyway.
- **Pairing opens the browser** to `/link` with the code filled in.
  With no server yet, a page on `127.0.0.1` asks for its address first.
- Release builds: a Windows installer, a macOS `.dmg`, and Linux `.deb`
  and tarball. No AppImage: the program is already one static file.
- Signing when there's budget. Until then, the README says exactly which
  warning appears and how to get past it.

## Consoles

The hosted service needs HTTPS on the consoles: mbedTLS behind the
existing `Transport` interface, with a bundled CA set. The Switch comes
first. The console screens gain a QR code for linking. Plain HTTP stays
available for LAN self-hosting.

## Order of work

Each step ships on its own and leaves the tree working.

1. **Accounts and tenancy**: account model, migration of today's data
   into one owner account, email and passkey login, scoped blobs, the
   `/link` page with QR.
2. **Panel rebuild**: the design direction, Games and Game pages,
   timeline, conflict card with Undo, mobile layout, installable web app.
3. **Browser transfer**: upload with layout detection and a preview,
   "Download for…".
4. **Public API**: tokens, endpoints, OpenAPI.
5. **Desktop agent**: tray, autostart, emulator-exit sync, release
   builds for three OSes. Done, except signing.
6. **HTTPS on consoles**: Switch, then Wii U. The Switch has it; the
   Wii U waits on a source of randomness
   ([wiiu-plugin.md](wiiu-plugin.md#https)).
7. **Hosted operations**: S3 storage, quotas, email delivery, backups,
   privacy policy and terms, then launch.

## Open questions

- Login methods beyond email, passkeys, Google and GitHub (Discord?).
- Hosted domain and name. The product name must avoid Nintendo
  trademarks.
