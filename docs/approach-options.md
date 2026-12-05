# Approach: decisions

Decision 1 is settled (2026-12-05). Decisions 2 to 4 are still proposals.
The research behind them is in [research/](README.md#research), and the
design that follows from them is in [architecture.md](architecture.md).

## The pitch, after research

> Your real Switch and Wii U, and the emulators on your PC and phone,
> share one save history per game. Saves sync when you start and stop
> playing. Conflicts are detected, never silently overwritten.

The emulator-to-emulator part exists (RomM with sigil, Hoard). The
console part does not. The project's identity, and most of its hard
engineering, is the **console clients**:

- A Switch sysmodule that reads and writes native save data through
  `fs`, and finds out when games start and stop.
- A Wii U Aroma plugin that syncs on game start and exit.

That is also what gets stars. "Sync your actual Switch saves with Eden on
your phone" is a one-line demo nobody else can show.

## Decision 1: our own server, or a RomM client? (decided: C)

### A. Standalone: Go server plus our own clients

Go + templ/htmx + SQLite, our own protocol, and a single binary or Docker
image.

- Full control of the sync model and the UI. One coherent project, which
  is easy to present.
- We also have to build accounts, device pairing, storage, the web UI
  and emulator layouts. Hoard, RomM and others already did these.
- We compete with RomM, which has 14.6k stars and an active save team,
  for the same users.

### B. RomM-native: build the clients RomM lacks

Target RomM's device-sync API. Ship the Switch sysmodule, the Wii U
plugin and maybe a PC/Android agent, and use sigil for emulator layouts.

- The server, the conflict model and the emulator layouts already exist.
  All of the effort goes into the new part.
- RomM's users are exactly our audience, and they will want this.
- Downside: we're a satellite. RomM's API changes under us (rommsync-nx
  already pins "5.4.0 or later"). Requiring a full RomM install with a
  ROM library just to sync saves is a heavy ask.
- The Go server and htmx stack from the original idea mostly go away.

### C. Standalone server, with interop at the edges

Like A, but:

- Learn emulator layouts from **sigil** (MPL-2.0, a C library), which
  documents and tests them on devices.
- Accept **JKSV WebDAV uploads**, so Switch users without our sysmodule
  can still push.
- Possibly a RomM import/export later.

This keeps the Go server and our own sync model.

**Decided: C, and the code is ours.** We write the server, the protocol,
the sync engine, the emulator layout code and every client. We borrow
three things:

- **Libraries we link:** toolchains and well-known libraries (libnx, wut,
  WUPS, libmocha, curl, mbedTLS, SQLite, templ, htmx).
- **Knowledge:** sigil's docs and switchbrew, cited in our docs where we
  use them. sigil is not linked. It may serve as a test oracle: run both
  on the same fixture folders and compare results.
- **Compatibility:** JKSV's WebDAV upload format and RomM import/export
  are ways in for other tools' users, not dependencies.

B's lesson still applies: the server is the easy part, so keep it small
and spend the effort on the console clients and on correctness.

## Decision 2: what ships first

The smallest version that proves the idea:

1. Go server: devices, pairing, content-addressed snapshots, lineage
   conflicts, a web panel that shows the history.
2. Go PC agent: Eden and Ryujinx, watching folders, with sync when the
   emulator closes.
3. Switch homebrew **app** (not a sysmodule yet): pull and push for the
   native saves, using the same protocol.

Then the sysmodule, the Wii U plugin, and Android, in that order. The
Wii U plugin could come before the sysmodule, because its hooks are
already there.

## Decision 3: languages

| Piece | Language | Why |
|---|---|---|
| Server | Go, templ, htmx, SQLite | Your pick, and it fits |
| PC agent | Go | Shares protocol code with the server, cross-compiles, fsnotify |
| Switch | C++ (libnx) | The only real option |
| Wii U | C++ (wut, WUPS) | The only real option |
| Android | Kotlin | SAF and the DocumentsProvider grant need the Android APIs. |
| Shared console core | C or C++ | One sync engine for Switch and Wii U: protocol, manifests, hashing, state. Testable on a PC, as rommsync-nx does. |

The shared console core is where most of the interesting code lives. It
should build and pass tests natively before anything touches hardware.

## Decision 4: protocol shape

Plain HTTPS + JSON, plus blob upload and download by hash. The negotiate
step is one round trip: "this is my base and my manifest; tell me what
to do." That keeps the console side dumb and testable. Avoid gRPC and
WebSockets on the console side: TLS and memory are tight on both
consoles.

## Hardware checks before committing

These decide whether the automatic console story works. Each one is an
evening with a test homebrew:

1. Switch: can a sysmodule poll `pmdmntGetApplicationProcessId` and open
   the save right after a game exits? What error do we get while the game
   runs?
2. Switch: can `pmdmntHookToCreateApplicationProcess` hold a launch long
   enough to pull a save, with Atmosphère's own `dmnt` running?
3. Wii U: from a plugin in `ON_APPLICATION_START`, can we open a socket
   and write into the game's save folder before the game reads it?
4. Android: does a SAF tree grant on Eden's DocumentsProvider survive an
   Eden update?

## Name

`transaver` is free on GitHub (only unrelated zero-star repos use it).
