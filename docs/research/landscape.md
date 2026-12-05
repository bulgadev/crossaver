# Landscape: who already syncs saves, and what is left

Researched 2026-12-05. Star counts and versions are from that day.

## Summary

Syncing emulator saves between PCs, handhelds and phones is a crowded
space, and the strongest player is RomM. Syncing the save data of a
**real** Switch or Wii U, meaning the save the console's own OS keeps for
an installed game, has no automatic tool. Every option today is manual:
open JKSV or SaveMii, export, move the file, import. That is the gap.

## RomM and its ecosystem

[RomM](https://github.com/rommapp/romm) (14.6k stars, AGPL-3.0) is a
self-hosted ROM manager. Over 2025–2026 it grew a full save-sync backend,
and it is the closest thing to what we want to build.

- **Snapshots and channels** (`docs/BACKEND_ARCHITECTURE.md` §7.6a). Each
  game save lives in a channel with a "current" snapshot. A push names the
  snapshot it was based on. A push from a stale base is not discarded: it
  is kept as a branch and answered `409 moved`. That is git's
  fast-forward rule applied to saves.
- **Identity hash.** For systems it understands, RomM ignores clock files
  (and Pokémon scratch RAM) when deciding whether a save changed, so
  "I opened the game and quit" doesn't count as progress.
- **Device sync API** (`/api/sync/negotiate`, 5.4.0+). The client
  reports hashes, the server returns a per-save action, and the client
  obeys.
- **WebDAV surface for RetroArch Cloud Sync** at `/api/sync/retroarch/`.
- Saves can be `SINGLE`, `MULTI` or `FOLDER` shaped, so a Switch save
  directory fits.

[argosy-sigil](https://github.com/rommapp/argosy-sigil) (MPL-2.0, C, 7
stars, started 2026-05) is the RomM project's save-layout library. Given
an emulator and its save root, it finds one game's files, packs them into
a unit and restores them. For our consoles:

- **Switch:** layouts for Eden, Citron, Sudachi and yuzu (the legacy
  `nand/user/save/0000000000000000/...` tree), Ryujinx and Kenji-NX (it
  parses Ryujinx's `imkvdb.arc` save index), and Skyline/Strato. A unit
  uses the yuzu-fork names, so one moves between Ryujinx and Eden
  unchanged. It does **not** handle Eden's newer
  `user/save/account/<uuid>/...` layout. It has no notion of a real
  console.
- **Wii U:** a Cemu layout, per account and common. No real console.
- Bindings: C, Kotlin/JNI (Android), Python (used by the RomM server).

[rommsync-nx](https://github.com/armaatus/rommsync-nx) (7 stars, MIT,
v1.0.0-rc2, "not yet run on a Switch") is a Switch sysmodule plus Tesla
overlay that speaks RomM's device-sync protocol. It syncs saves for
**retro games played on the Switch** through Tico and RetroArch. It does
not touch native Switch save data: there is no `fsOpenSaveDataFileSystem`
call in the tree. It still matters to us. It shows that a background
sysmodule doing HTTPS sync with conflict handling is viable, and it never
syncs while a game is running.

[Argosy](https://github.com/rommapp/argosy-launcher) (769 stars) is
RomM's Android client.

## Native console save managers (manual)

- **JKSV** ([J-D-K/JKSV](https://github.com/J-D-K/JKSV), GPL-3.0, C++/libnx,
  latest release 2025-12-02). The standard Switch save manager. It can
  upload ZIP backups to Google Drive or WebDAV (`sdmc:/config/JKSV/webdav.json`
  with `origin`, `basepath`, `username`, `password`). Uploads go to
  `<basepath>/<title folder>/<backup>.zip` using PUT, MKCOL and PROPFIND
  (`Depth: 1`). Since 2025-08 each backup ZIP carries a metadata file.
  Cloud backup requires ZIP export. It is manual: you open JKSV and press
  a button.
- **Checkpoint** (3DS and Switch): manual, local only.
- **SaveMii** (Wii U, [Xpl0itU/savemii](https://github.com/Xpl0itU/savemii)):
  manual backup and restore to `sd:/wiiu/backups/<titleid>/<slot>/`. It can
  import Cemu saves if you put the folders in the right place.
- **Nintendo Switch Online Save Data Cloud**: official, paid. It only
  restores to Nintendo hardware, doesn't cover every game, and downloading
  overwrites the local save with no undo.

No Aroma (Wii U) plugin that backs up or syncs saves turned up.

## PC and emulator sync tools

| Project | Stars | Notes |
|---|---|---|
| [OpenSave](https://github.com/Liquid-co/OpenSave) | 277 | Go, peer-to-peer, PC games |
| [Hoard](https://github.com/rleeon/hoard) | 233 | Rust, AGPL. Content-addressed storage (SHA-256, zstd, chunking), negotiated uploads, process polling to detect play. Self-host via Docker. Covers Ryujinx, Eden, Cemu and others through presets. No console clients. No documented conflict rule. |
| [carryover](https://github.com/akfaiz/carryover) | 42 | Go launcher, PC/Mac/Deck/Android |
| [SaveState](https://github.com/Matteo842/SaveState) | n/a | Windows/Linux backup manager, 28+ emulators |
| [EdenSaveSync](https://github.com/jhuerta27/EdenSaveSync) | 3 | Android, Eden only, Google Drive |

The `save-sync` GitHub topic has 69 repos. Its top entries sit in the
low hundreds of stars. Save sync alone does not get much attention. A
tool that does something the others can't has a better shot.

Generic tools people use today: Syncthing (Eden ships a
[Syncthing guide](https://git.eden-emu.dev/eden-emu/eden/src/branch/master/docs/user/SyncthingGuide.md)
that warns about conflict files and lost progress), RetroArch Cloud Sync
(WebDAV), and EmuDeck CloudSync (rclone).

## What nobody does

1. Reads and writes a **real Switch's** native save data on its own, in
   the background.
2. Does the same on a **real Wii U**, hooked into game start and exit.
3. Treats "Zelda on my Switch, profile A" and "Zelda in Eden on my phone,
   profile B" as **one save history** with conflict detection.

RomM and sigil cover point 3 for emulators. Points 1 and 2 are open.
