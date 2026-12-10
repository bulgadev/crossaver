# Server

`crossaver-server` is one binary: the device API, the web panel, the
database and the blob store. It's pure Go (the SQLite driver is
`modernc.org/sqlite`), so it cross-compiles with no C toolchain.

## Running it

```sh
go build -o crossaver-server ./cmd/crossaver-server
./crossaver-server -addr :8420 -data /var/lib/crossaver
```

| Flag | Environment | Default |
|---|---|---|
| `-addr` | `CROSSAVER_ADDR` | `:8420` |
| `-data` | `CROSSAVER_DATA` | `data` |
| `-url` | `CROSSAVER_URL` | none. The address people reach the server at, such as `https://saves.example.com`, used in emailed links and for passkeys. Required when email is set up. |
| | `CROSSAVER_SMTP_URL` | none, so no email. `smtp://user:pass@host:587` (STARTTLS) or `smtps://user:pass@host:465`. See below. |
| | `CROSSAVER_MAIL_FROM` | none. Required with `CROSSAVER_SMTP_URL`, e.g. `crossaver <noreply@example.com>`. |
| | `CROSSAVER_REGISTRATION` | `closed`. `open` lets anyone with an email address make an account, and needs email or a sign-in provider set up. |
| | `CROSSAVER_GOOGLE_CLIENT_ID`, `CROSSAVER_GOOGLE_CLIENT_SECRET` | none. Both set turns on "Continue with Google". See below. |
| | `CROSSAVER_GITHUB_CLIENT_ID`, `CROSSAVER_GITHUB_CLIENT_SECRET` | none. Both set turns on "Continue with GitHub". |
| `-homepage` | `CROSSAVER_HOMEPAGE` | off. On, signed-out visitors get the project's homepage at `/`, and `/download` lists the latest release ([homepage.md](homepage.md)). For the public server. |
| `-downloads` | `CROSSAVER_DOWNLOADS` | none. A folder of release files the downloads page offers from this server, ahead of GitHub's ([homepage.md](homepage.md#the-downloads-page)). |
| `-account-quota` | `CROSSAVER_ACCOUNT_QUOTA` | `1G` with open registration, `0` (no limit) when closed. The most each account may store, counting each distinct file once across its history. Bytes, or with a `K`, `M` or `G` suffix (powers of 1024); `0` is no limit. |
| `-trust-proxy` | `CROSSAVER_TRUST_PROXY` | off. On, per-network rate limits read the client's address from `CF-Connecting-IP`, `X-Real-IP` or `X-Forwarded-For`. Set it only behind a reverse proxy that overwrites those headers; otherwise anyone can claim any address. |
| `-debug` | `CROSSAVER_DEBUG` | off (logs every request when on) |

Or with Docker, using the `Dockerfile` at the root of the repository:

```sh
docker build -t crossaver-server .
docker run -d --name crossaver -p 8420:8420 -v crossaver-data:/data crossaver-server
docker logs crossaver
```

The image runs as the distroless `nonroot` user (uid 65532). A named
volume gets the right ownership automatically. If you bind-mount a host
folder instead, make it writable by uid 65532.

## First start and signing in

A server with no owner prints a setup link in its log each time it
starts:

```
  This server has no owner yet. To create the owner account, open:

    http://<this server>:8420/setup?code=7PSG-J8SX
```

Opening it creates the owner account: you enter your email address and a
password, and you're signed in. The code in the link is what stops
anyone else on the network from claiming the server first. It's new on
every start and stops working once setup is done.

After that, people sign in with their email and password, or with any
configured provider (Google, GitHub), an emailed sign-in link, or an
optional passkey.

**Without email.** Leave `CROSSAVER_SMTP_URL` unset and password sign-in
still works everywhere, including over plain HTTP on a home network. If
you forget your password or want a one-time sign-in link, run on the
host:

```sh
crossaver-server reset-password -data /var/lib/crossaver        # reset owner's password
crossaver-server login-link -data /var/lib/crossaver            # one-time sign-in link
crossaver-server login-link -data /var/lib/crossaver ana@example.com
docker exec crossaver /crossaver-server reset-password          # Docker
```

Each prints a link that works once, within 15 minutes.

**Email.** Any SMTP provider works. With
`CROSSAVER_SMTP_URL=smtps://user:pass@smtp.example.com`, the server
connects with TLS. With `smtp://`, it requires STARTTLS, except to
`localhost`, where a local relay can take mail in plain text. Characters
like `@` in the user name or password go percent-encoded (`%40`).

**Passkeys.** Passkeys are optional. Once signed in, anyone can add one
on the Settings page, then sign in with their device's fingerprint, face
or screen lock. Browsers only allow passkeys on HTTPS pages or on
`localhost`, and a passkey belongs to one domain, so the server offers
them only when `CROSSAVER_URL` is an `https://` address, or
`http://localhost:…`. A server reached as `http://192.168.1.20:8420` has
no passkeys; put it behind a reverse proxy with HTTPS (see
[security.md](security.md#not-covered-yet)) to get them. Changing the
domain in `CROSSAVER_URL` later strands existing passkeys: they keep
working only at the domain they were made on.

**Google and GitHub.** Each needs an app registered with the provider,
whose id and secret go in the variables above, and `CROSSAVER_URL` set:

- Google: at console.cloud.google.com, APIs & Services, Credentials,
  create an OAuth client ID of type "Web application". Its authorized
  redirect URI is `<CROSSAVER_URL>/login/google/callback`.
- GitHub: at github.com/settings/developers, create an OAuth app. Its
  callback URL is `<CROSSAVER_URL>/login/github/callback`.

Someone signing in this way lands in the account with the same email
address as their Google or GitHub account (a verified one; the providers
say which). From then on the link is by the provider's user id, so it
survives a change of address there. With registration open, an address
with no account gets a new one.

**Registration.** Closed by default: the owner's account is the only one,
and anyone else asking for a sign-in email gets a page that looks the
same but no email. `CROSSAVER_REGISTRATION=open` is for running a public
server: any address that receives the email gets a new account.

See [security.md](security.md) before exposing it beyond your home
network: the server itself doesn't do TLS.

## Data folder

```
data/
  crossaver.db          SQLite, WAL mode (plus -wal and -shm files)
  blobs/ab/cd/<sha256>  file contents, stored once each
```

To back up, stop the server and copy the folder. Or, while it runs, use
`sqlite3 crossaver.db ".backup out.db"` and copy `blobs/`. Blobs are
never modified after they're written, so copying them while the server
runs is safe.

Blobs are removed only by the hourly cleanup, and only once nothing in
the database uses them and they're over an hour old. It runs once at
start and then every hour: it deletes expired sessions and pairings,
sign-in tokens over a day old, and claims on blobs that no snapshot or
RetroArch file uses, then removes from disk the blobs nothing claims and
temporary files left in `blobs/tmp/`. Uploading a blob the server
already has resets its hour, so an upload waiting for its commit is
never removed.

The HTTP server gives a request 10 seconds to send its headers and 5
minutes to arrive in full, and a response 5 minutes to go out, so a
stalled client can't hold a connection forever.

## Database

The schema starts at `internal/store/schema.sql` (version 1), and each
later version is a `migrate_vN.sql` on top of it. The version is in
`PRAGMA user_version`. The server migrates on start, one version at a
time, each in its own transaction with a foreign key check before it
commits. A fresh database runs every step, so every test run exercises
the migrations.

Upgrading from version 1 (before accounts) puts everything in one owner
account with no email. The setup link then claims that account, and
existing device tokens keep working.

| Table | Holds |
|---|---|
| `accounts` | email, whether it's the owner, the passkey user handle |
| `identities` | Google and GitHub accounts linked to an account: provider, the provider's user id, the email it came with |
| `passkeys` | per account: credential id, public key and counter (as JSON), a name, when added and last used |
| `sessions` | signed-in browsers: token hash, expiry |
| `access_tokens` | tokens for the public API: account, name, token hash, scopes, expiry, last used |
| `login_tokens` | sign-in emails in flight: link hash, code hash, attempts |
| `players` | people, per account. Every account starts with one. |
| `devices` | paired devices: account, name, kind, token hash, last seen, revoked |
| `pairings` | pairing requests in flight, and the account that approved each |
| `profiles` | a device's local profiles, and the player each is bound to |
| `lines` | one per (player, game), with the game's title and the head |
| `snapshots` | manifest (canonical text), content hash, size, parent, merge parent, the profile that made it, where it came from (`sync`, `choice`, `restore`, `upload`), pinned, note |
| `bases` | per (profile, line): the snapshot that profile last synced |
| `conflicts` | open and resolved conflicts. At most one open per (line, profile). |
| `account_blobs` | which account may read which blob, its size (for the account's quota) and when it was claimed (since schema version 9) |
| `webdav_files` | RetroArch's non-save files, per player: path, SHA-256, MD5, size |
| `blob_md5` | the MD5 of a blob, which RetroArch's manifest uses |
| `settings` | the setup code's hash, until setup is done |

The database runs with a single connection. Every write is a short
`BEGIN IMMEDIATE` transaction, so the sync rule always sees a consistent
state, and two devices committing at once are serialised, not raced.

## Panel

templ components rendered on the server, with htmx for the parts that
update in place. There's no build step for the browser. Everything it
loads is in `internal/server/static`: htmx, the IBM Plex fonts (so the
panel makes no third-party requests), the stylesheet, and two small
scripts. `panel.js` saves the browser's timezone in a cookie, so the
server can write times like "today 18:42" in the viewer's zone (the
binary embeds `time/tzdata`, since the Docker image has no zoneinfo).
It also sends an upload as soon as a zip or folder is chosen, and runs
Copy buttons, which stay hidden without it. `passkeys.js` runs the passkey buttons, which the server renders hidden
and the script shows only in browsers that support passkeys.

The panel is an installable web app: `manifest.webmanifest` and the
icons (drawn in `icon.svg`, with PNGs at the sizes phones ask for) let
"Add to Home Screen" or "Install" open it in its own window. There's no
service worker, since the panel needs the server anyway.

The screens follow [design.md](design.md):

- **Sign in**: `/setup`, `/login`, `/login/code`, `/login/verify`,
  `/login/passkey`, and `/login/google` or `/login/github` with their
  `/callback`. See [security.md](security.md#accounts-and-signing-in).
- **Games** (`/`): every game, those that need a choice first, with when
  it was last saved and which device sent it. The Player column appears
  once an account has more than one player.
- **A game** (`/games/{id}`): the choice box when two devices changed the
  save from the same version, then every version as a graph. Lane 0 is
  the current save's ancestry, and versions that weren't chosen get
  their own lanes. Each version can be used again or downloaded, as
  crossaver's zip or laid out for JKSV, Eden or Cemu. Choosing, using an old version and uploading show an undo bar;
  Undo is one more restore, so history stays append-only.
- **Upload a save** (`/games/{id}/upload`): a zip or a folder becomes the
  current save. See [transfer.md](transfer.md). Pinning is in the
  store and the API but not shown, as nothing prunes versions yet.
- **Devices** (`/devices`): linked devices, each with its profiles and
  whether each one syncs (or, with several players, whose saves it
  holds), plus Rename (`/devices/{id}/rename`) and Unlink. Devices send
  their name only when they pair, so a new name sticks. Adding a player
  is here too.
- **Link a device** (`/link`): approves a device's code. With
  `?code=K7QM-3XRA`, the page names the device and only asks for a
  click.
- **Settings** (`/settings`): the email address, linked Google and
  GitHub accounts, passkeys, and access tokens for the
  [public API](public-api.md) (`/settings/tokens/new`).

The templates are in `internal/server/panel.templ`. After editing it, run
`templ generate`; the generated `panel_templ.go` is committed, so a plain
`go build` works without templ installed.
