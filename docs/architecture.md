# Architecture

Status: proposal (2026-12-05). This follows decision 1 (option C) in
[approach-options.md](approach-options.md). Nothing here is built yet.
Names, endpoints and layouts can still change.

## Pieces

```
   Switch                    Wii U                     PC / phone
 ┌──────────────┐        ┌──────────────┐        ┌───────────────────┐
 │ app (.nro)   │        │ Aroma plugin │        │ agent (Go)        │
 │ sysmodule    │        │  (.wps)      │        │  Eden, Ryujinx,   │
 │  (later)     │        │              │        │  Cemu             │
 └──────┬───────┘        └──────┬───────┘        ├───────────────────┤
        │  console core (C++)   │                │ Android app (later)│
        └───────────┬───────────┘                └─────────┬─────────┘
                    │        HTTPS + JSON, blobs by hash   │
                    └──────────────────┬───────────────────┘
                              ┌────────▼────────┐
                              │ server (Go)     │
                              │  API, web panel │
                              │  SQLite + blobs │
                              └─────────────────┘
```

| Piece | Language | Job |
|---|---|---|
| `server` | Go, templ, htmx, SQLite | Stores snapshots, decides sync actions, pairs devices, serves the web panel |
| `agent` | Go | Runs on PCs. Finds emulator saves, watches for play sessions, syncs |
| `console/core` | C++17 | The sync engine shared by the Switch and Wii U clients. Builds and is tested on a PC |
| `console/switch` | C++, libnx | Reads and writes native saves through `fs`. App first, sysmodule later |
| `console/wiiu` | C++, wut, WUPS | Plugin that syncs on game start and exit |
| `android` | Kotlin | Later. Eden and Cemu through the system file picker (SAF) |

The server is deliberately boring. The difficult parts are on the
clients: native save access, knowing when a game starts and stops, and
writing a save back without ever losing one.

## Concepts

**Game.** A platform plus the platform's own title ID:
`switch:0100F2C0115B6000`, `wiiu:00050000-101C9500`. Names and art are
display metadata, never keys.

**Player.** A person, defined on the server. Devices know players only
through bindings.

**Binding.** "On this device, local profile X is player P." A Switch
account UID, an Eden UID, a Ryujinx UID, a Wii U persistent ID
(`80000001`) or a Cemu account. Bindings are set in the web panel when a
device first reports its profiles. A save from an unbound profile is
never uploaded or written.

**Line.** One save history: (player, game). A snapshot on a line holds
both parts of the game's save:

```
account/   the player's own save   (Switch account save, Wii U user/<pid>/)
device/    shared by the console   (Switch device save, Wii U user/common/)
```

Each client maps its local folders onto these two names. Converting
between a console and an emulator is this mapping and nothing more.

**Snapshot.** An immutable manifest: sorted entries of (path, size,
SHA-256), plus parent snapshot, device, game version and server
timestamp. Its ID is the SHA-256 of the canonical manifest, so the same
content always has the same ID.

**Blob.** File content, stored once by its SHA-256 and compressed with
zstd on disk.

**Head.** The current snapshot of a line. **Base**: for each (device,
line), the snapshot the device last synced. The server keeps track of
bases, so a device with lost local state can recover.

## Sync decision

This is the core rule of the project. The full reasoning is in
[research/sync-model.md](research/sync-model.md).

A client sends: line, its base, and the manifest of what is on disk now.
The server answers with one action:

| Condition | Action |
|---|---|
| local == head | `none` |
| local == base, base != head | `pull` head |
| local != base, base == head | `push`: list the blobs the server is missing |
| local != base, base != head | `conflict`: the server stores the local snapshot as a branch and head stays |
| no base, no head | `push` (first upload) |
| no base, head exists, no local save | `pull` |
| no base, head exists, local differs | `conflict` (a device joining with its own progress) |

Rows are checked in order. The first row covers devices that already
hold the head through some other route.

"local" means the canonical hash of the local manifest, after ignore
rules. A conflict is never resolved by a client on its own. The web panel
shows both branches ("Switch, 2h ago, 41:12 played" vs "Eden on phone,
10 min ago") and the user picks one, which becomes the new head with
both as parents. Nothing is deleted.

The push is two-phase: upload missing blobs, then
`POST snapshot {parent: base}`. The server accepts it only if `parent`
is still head at that moment (compare-and-swap in one SQLite transaction).
Otherwise it stores the snapshot as a branch and answers `409` with the
new head, so two devices pushing at once can't overwrite each other.

## Restore on a device

Same order on every client:

1. If the local save differs from base, push it first (or keep a local
   copy if offline). Nothing gets overwritten that the server hasn't
   stored.
2. Download blobs and check their hashes.
3. Write into a staging area, then commit:
   - Switch native: write inside the mounted save filesystem, then
     `fsFsCommit`. Commit is all-or-nothing.
   - Emulators: write to a sibling temp folder, then rename. Only when
     the emulator is not running, because Ryujinx keeps the save open.
   - Wii U: temp folder, then rename. The recovery step on next boot is
     still open (see [research/wiiu.md](research/wiiu.md)).
4. Record the new base locally and on the server.

## Protocol (v1 draft)

HTTPS with JSON bodies. Devices authenticate with a bearer token.

| Method and path | Purpose |
|---|---|
| `POST /api/v1/pair` | Device starts pairing and gets a short code |
| `POST /api/v1/pair/poll` | Device polls until the user approves the code in the panel, then gets its token |
| `PUT /api/v1/devices/self/profiles` | Report local profiles, so the panel can bind them |
| `POST /api/v1/sync` | `{game, profile, base, manifest, game_version}` → an action |
| `HEAD`/`PUT`/`GET /api/v1/blobs/{sha256}` | Blob transfer. The server re-hashes on PUT |
| `POST /api/v1/snapshots` | Commit a push: `{line, parent, manifest, meta}`. Returns `201` or `409` |
| `POST /api/v1/lines/{id}/ack` | "I now hold snapshot X", which updates the base |

Pairing follows the shape of the OAuth device flow (RFC 8628): the
console shows a code, the user types it in the panel, and no password is
ever typed on a controller.

The console side never parses more JSON than it needs. Responses are
small and flat, and blob bodies are raw bytes, so the Switch and Wii U
clients get by with a minimal JSON reader and streaming HTTP.

## Server

- One binary, `transaver-server`. Config from flags and environment.
  A Docker image too.
- SQLite in WAL mode (an on-disk log that lets readers and the writer
  work at the same time), through a pure-Go driver, so the binary
  cross-compiles with no C toolchain.
- Blobs under `data/blobs/ab/cd/<sha256>.zst`. A storage interface leaves
  room for S3 later, but v1 is local disk.
- Web panel with templ and htmx: lines per game, the history of each line
  drawn as a graph, conflict resolution, device pairing, profile
  bindings, pinning and pruning snapshots.
- Later: `/dav/` WebDAV endpoint for JKSV uploads. A JKSV ZIP is
  unpacked into a snapshot on the line bound to that device.

## PC agent

- `transaver` binary, runs as a user service. One config file listing
  emulator roots, with auto-detection of the default paths for each OS.
- Layout code per emulator, written by us:
  - **Eden and the other yuzu forks.** Legacy and newer layouts,
    including the UID byte-order difference.
  - **Ryujinx.** Parse the `imkvdb.arc` save index to find a game's
    folder. Read only `0/`. To restore a save for a game Ryujinx has never
    run, add an index entry and raise `lastPublishedId`. This is the
    riskiest layout and comes after Eden.
  - **Cemu.** `mlc01/usr/save/...` and `account.dat`.
- Knowing when to sync: watch the save folders and the emulator process.
  Push after the emulator exits, or once a save has gone quiet for N
  seconds while it runs. Pull only while the emulator is closed.
- Each layout is tested against fixture folders taken from real
  installs. sigil can optionally run on the same fixtures as a second
  opinion.

## Console core

C++17 with no exceptions or RTTI on console builds. It has these parts,
each behind an interface so the whole engine runs and is tested on a
PC:

| Part | Console implementation | Test implementation |
|---|---|---|
| Save access (list, read, write, commit) | libnx `fs`, Wii U FS through libmocha | a temp directory |
| HTTP | curl + mbedTLS | an in-process fake server, plus the real Go server in integration tests |
| SHA-256 | libnx hardware SHA on Switch, mbedTLS on Wii U | mbedTLS |
| State (token, bases, queue) | a small file on SD | a temp directory |
| Clock and log | platform | fake |

The engine is the same state machine everywhere: scan → manifest →
`/sync` → push, pull or record a conflict → ack. Running it against the
real Go server in CI is how we test the console clients without a
console.

## Repository layout

```
cmd/transaver-server/     server main
cmd/transaver/            PC agent and CLI
internal/protocol/        wire types, shared by server and agent
internal/manifest/        canonical manifest, hashing, ignore rules
internal/server/...       HTTP handlers, store, sync decision, web panel
internal/agent/...        emulator layouts, watchers
console/core/             C++ sync engine, with native CMake tests
console/switch/           libnx app (later sysmodule)
console/wiiu/             WUPS plugin
docs/
```

One Go module at the root. The console code builds with devkitPro in
Docker, so contributors don't need a local toolchain.

## What we borrow

| Thing | How |
|---|---|
| libnx, wut, WUPS, libmocha, curl, mbedTLS, zstd, SQLite, templ, htmx | linked or vendored, the normal way |
| switchbrew, sigil docs, Eden and Ryujinx source | knowledge, cited where used |
| sigil | optional test oracle on fixtures, not linked |
| JKSV WebDAV format, RomM | compatibility at the edges, later |

Everything else is ours.

## Open questions

- Hardware checks 1–4 in [approach-options.md](approach-options.md#hardware-checks-before-committing).
- Ignore rules: which files a game rewrites without progress. Start with
  none and add them per game, with a test for each.
- Encryption at rest, or end to end. The server sees saves in the clear
  in v1. End-to-end encryption would break server-side dedup between
  players, which doesn't matter much, and would make JKSV import
  impossible. Revisit after v1.
- Multi-user servers. v1 has one owner with several players. Accounts
  for separate households are out of scope.
