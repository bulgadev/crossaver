# Architecture

How the pieces fit. Each piece has its own page with the details, and
[decisions.md](decisions.md) says why it's built this way.

## Pieces

```
   Switch                    Wii U                     PC
 ┌──────────────┐        ┌──────────────┐        ┌───────────────────┐
 │ app (.nro)   │        │ Aroma plugin │        │ agent (Go)        │
 │              │        │  (.wps)      │        │  Eden, Ryujinx,   │
 │              │        │              │        │  Cemu             │
 └──────┬───────┘        └──────┬───────┘        └─────────┬─────────┘
        │  console core (C++)   │                          │
        └───────────┬───────────┘                          │
                    │      HTTP + JSON, blobs by hash      │
                    └──────────────────┬───────────────────┘
                              ┌────────▼────────┐
                              │ server (Go)     │
                              │  API, web panel │
                              │  SQLite + blobs │
                              └─────────────────┘
```

| Piece | Where | Status | Page |
|---|---|---|---|
| Server and panel | `cmd/crossaver-server`, `internal/server`, `internal/store` | working | [server.md](server.md) |
| PC agent | `cmd/crossaver`, `internal/agent` | working, tested on synthetic installs | [pc-agent.md](pc-agent.md), [emulators.md](emulators.md) |
| Console core | `console/core` | working, tested natively against the server | [console-core.md](console-core.md) |
| Switch app | `console/switch` | builds; awaiting a hardware test | [switch-app.md](switch-app.md) |
| Wii U plugin | `console/wiiu` | builds; never run on hardware | [wiiu-plugin.md](wiiu-plugin.md) |

The server is deliberately boring. The hard parts are on the clients:
native save access, knowing when a game is running, and writing a save
back without ever losing one.

## Concepts

**Game.** A platform plus the platform's own title id:
`switch:0100F2C0115B6000`, `wiiu:00050000-101C9500`. Names are display
metadata, never keys.

**Account.** Someone who signs in to the panel, with an email address.
Everything below belongs to one account, and accounts can't see each
other's data. A self-hosted server usually has one, the owner's.

**Player.** A person whose saves are kept, inside an account. An account
starts with one; a household sharing a console adds more.

**Profile.** A user on a device: a Switch account, an Eden user, a Wii U
account. Each device reports its profiles, and in the panel each one is
bound to a player. A profile that isn't bound syncs nothing.

**Line.** One save history, for one player and one game. Every snapshot
on a line has two areas:

```
account/   the player's own save   (Switch account save, Wii U user/<id>/)
device/    shared on the console   (Switch device save, Wii U user/common/)
```

Each client maps its folders onto these two names. Moving a save between
a console and an emulator is that mapping and nothing else: the files
themselves are byte-identical.

**Snapshot.** A stored version: a manifest of (path, size, SHA-256),
plus a parent, an optional merge parent, the profile that made it, and
the time. Snapshots are never changed or deleted.

**Blob.** File content, stored once by SHA-256 however many snapshots
use it.

**Head and base.** The head is a line's current snapshot. A base is, for
one profile, the snapshot it last synced. Both are on the server.

## Syncing

Every client runs the same loop for each save:

1. Scan the save and compute its manifest and content hash.
2. `POST /sync`. The server runs the [sync rule](sync-rule.md) on
   (local, base, head, in-conflict) and answers `none`, `push`, `pull`,
   `conflict` or `wait`.
3. **Push or conflict:** upload the blobs the server lacks, then
   `POST /commit`. The server runs the rule again inside the write
   transaction, so a push that lost a race is stored as a conflict branch
   instead of overwriting the head.
4. **Pull:** download and verify every file, write them all-or-nothing,
   read the save back, and `POST /ack` with the hash actually on disk.

Conflicts are resolved by a person in the panel, never by a client. The
chosen side becomes a new head with both sides as parents, so every
device moves on with an ordinary pull.

The wire format is in [protocol.md](protocol.md), and what protects what
is in [security.md](security.md).

## Two engines, one behaviour

The sync loop exists twice: in Go (`internal/syncer`, used by the agent)
and in C++ (`console/core`, used by the consoles). The consoles can't run
Go, and the PC agent gains nothing from C++. To keep the two from
drifting apart:

- Both compute the canonical manifest and check the same test vector.
- `test/coreinterop` runs the C++ engine and the Go engine as two devices
  against a real server, and compares the files on disk after every step.

## Writing a save safely

Every client writes a pulled save the same way: stage it in full, verify
it, then commit in one step that can't be left half done.

| Client | Staging | Commit |
|---|---|---|
| PC agent, Wii U | `<folder>.crossaver-new`, per area | rename swap through `<folder>.crossaver-old`, repaired on next scan if interrupted |
| PC agent, shared save folders (RetroArch, GameCube, PSP, PS2) | each file staged next to its place | each file renamed in, the old one kept as `<file>.crossaver-old` until all are in, undone on failure ([pc-agent.md](pc-agent.md#restores)) |
| Switch | writes inside the mounted save filesystem | `fsFsCommit`, which is journaled |

Emulators are only touched while closed. On consoles, a save is only
touched while its game isn't running.

## Repository layout

```
cmd/crossaver-server/    server
cmd/crossaver/           PC agent
internal/protocol/       wire types
internal/manifest/       canonical manifest and path rules
internal/syncrule/       the sync rule
internal/store/          SQLite: accounts, lines, snapshots, conflicts
internal/blobstore/      content-addressed files
internal/server/         HTTP API and web panel
internal/client/         Go client for the API
internal/savefs/         folder-backed and shared-folder saves with staged replace
internal/vfs/            the file calls savefs and the layouts make, with mounts
internal/syncer/         the Go sync engine
internal/agent/          emulator layouts and the agent loop
internal/ps2mc/          reads which games are on a PS2 memory card image
console/core/            the C++ sync engine, with native tests and cxs-core
console/switch/          libnx homebrew app
console/wiiu/            Aroma (WUPS) plugin
test/coreinterop/        C++ and Go engines against one server
docs/
```

One Go module at the root. The console code builds with devkitPro in
Docker, so contributors don't need the toolchains installed.

## Open questions

- **Ignore rules.** Some games rewrite a file without any progress, such
  as a timestamp or a play counter. Each such write would show up as a
  change. Start with none, and add them per game with a test each.
- **Encryption.** The server sees saves in the clear. End-to-end
  encryption would cost server-side dedup and make a JKSV import
  impossible. Revisit after v1.
- **HTTPS on consoles.** It needs mbedTLS on both consoles, or the Wii U's
  system SSL. Until then, keep the server on the home network or a VPN.
- **Ryujinx index writes**, so a game can be pulled into Ryujinx before
  it has ever run there.
