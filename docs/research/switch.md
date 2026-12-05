# Nintendo Switch: native saves and emulator saves

Researched 2026-12-05. Each claim is marked with how it was checked:

- **[source]** read in the code, with the commit noted
- **[doc]** stated by switchbrew or the project's own docs
- **[unverified]** plausible, but needs a test on hardware or in an emulator

## How the console stores a save

A save is a filesystem that `fs` (the filesystem service, `fsp-srv`)
mounts for one process. It is keyed by a `FsSaveDataAttribute`:
application ID, user ID (128-bit `AccountUid`), save type (account,
device, BCAT, cache, temporary) and index. On NAND it sits in the user
partition under a numeric save data ID that the system's save index
assigns. **[doc]**

Two consequences:

- Homebrew never sees a path like `.../<titleid>/`. It asks `fs` to open
  the save by attribute (`fsOpenSaveDataFileSystem` in libnx) and gets a
  mounted filesystem back. JKSV and Checkpoint both work this way.
- "Only one process (specifically only one IFileSystem session) can mount
  a given savedata at any given time." ([switchbrew, Filesystem services](https://switchbrew.org/wiki/Filesystem_services))
  **While a game runs, its save is locked.** The error is probably
  `ResultTargetLocked` (2002-0007), but no doc ties that code to this
  case. **[unverified]**

After unpacking, the files are the same bytes the game wrote. Exporting
from a console and importing into an emulator is a file copy plus picking
the right destination.

## Getting code onto the console

| Form | Runs when | Fits |
|---|---|---|
| Homebrew app (`.nro`) | You open it from hbmenu | Manual pull/push. Easiest to build. |
| Sysmodule | In the background from boot (Atmosphère) | Automatic sync. Must stay small in memory. |
| Tesla/Ultrahand overlay (`.ovl`) | Over a running game | Status and buttons for a sysmodule |

What a sysmodule can use to notice a game starting or ending **[doc]**,
from [switchbrew PM services](https://switchbrew.org/wiki/Process_Manager_services)
and libnx `pm.h`:

- `pmdmntGetApplicationProcessId`: the PID of the running game. Polling
  this is the simplest approach and the most likely to work.
- `pmdmntHookToCreateApplicationProcess`: an event for application
  launches. Atmosphère's own cheat and debug-monitor code uses the same
  interface. Whether two hooks can coexist, and whether hooking lets us
  hold a launch until a pull finishes, is **[unverified]**. If it works,
  this is the most valuable trick in the project: pull the newest save
  before the game boots.
- `pmshellGetProcessEventHandle` and `GetProcessEventInfo`: process
  exit events. On 10.0.0+ the shell wrappers moved into the `pgl`
  sysmodule. Who owns the event and whether we can share it is
  **[unverified]**.
- `pminfoGetProgramId(pid)`: maps a PID to its title ID.

rommsync-nx (a background module that does RomM sync on the Switch) avoids
all of this. It syncs at boot, on a timer and on demand, and skips any tick
while a game is running. That is a safe first version.

Networking from a sysmodule works. sys-ftpd and rommsync-nx do it, the
latter with HTTPS through curl and mbedTLS.

## JKSV interop

JKSV ([J-D-K/JKSV](https://github.com/J-D-K/JKSV), `rewrite` branch,
release 2025-12-02) reads `sdmc:/config/JKSV/webdav.json` and uploads ZIP
backups with `PUT` to `<basepath>/<title folder>/<name>.zip`. It lists
the server with `PROPFIND`, `Depth: 1`. **[source]** `source/remote/WebDav.cpp`

So a server with a small WebDAV endpoint would accept JKSV uploads with no
Switch code from us. That makes a useful bridge for early users, but it
cannot be the product: it's manual, and JKSV's folder names come from
title names, not IDs.

## Emulators

### Eden (and the other yuzu forks: Citron, Sudachi)

Commit `8caacfe` of [eden-emu/eden](https://git.eden-emu.dev/eden-emu/eden),
`src/core/file_sys/savedata_factory.cpp`. **[source]**

Legacy layout, used by almost every install:

```
<user dir>/nand/user/save/0000000000000000/<UID 32 hex>/<TitleID 16 hex>/
```

Built with `"{}save/{:016X}/{:016X}{:016X}/{:016X}"` and
`user_id[1], user_id[0]` (line 133): the high 64 bits first, uppercase.
Device saves use the all-zero UID.

A newer layout is tried first and used if its folder already exists
(`GetFutureSaveDataPath`, lines 26–50):

```
<user dir>/nand/user/save/account/<UID raw bytes, lowercase>/<TitleID>/0
<user dir>/nand/user/save/device/<TitleID>/0
```

**Same user, two different strings.** The legacy path prints the 128-bit
UID as a big-endian number. The newer path prints the raw bytes in memory
order (`UUID::RawString`, `src/common/uuid.cpp:148`), which on
little-endian hardware is the legacy string byte-reversed and in
lowercase. A client that string-compares user folders will miss half the
saves. sigil does not handle the newer layout.

Android: Eden's user dir is `getExternalFilesDir(null)`
(`DirectoryInitialization.kt:42`), which is `Android/data/<package>/files`.
Other apps can't read it directly on modern Android. Eden exports a
`DocumentsProvider` with authority `<applicationId>.user`
(`AndroidManifest.xml:118`, `features/DocumentProvider.kt`). An Android
client can request a persistent tree grant on it through the Storage
Access Framework (Android's system file picker) and read and write the
saves. **[source]** That this survives Eden updates and works across
Android versions is **[unverified]**.

### Ryujinx (Ryubing continuation)

Commit `6639e2d` (2026-12-01) of `git.ryujinx.app/ryubing/ryujinx`.
**[source]**

```
<base>/bis/user/save/<SaveDataId 16 hex>/0/   committed copy
<base>/bis/user/save/<SaveDataId 16 hex>/1/   working copy
```

From `src/Ryujinx/Common/ApplicationHelper.cs:115`: if `0/` exists it is
what loads next. Otherwise `1/` is used.

The folder name is an ID assigned by an emulated save index, not the title
ID. To go from (title, user) to a folder you have to parse the index,
`bis/system/save/8000000000000000/0/imkvdb.arc`
([IMKV format](https://switchbrew.org/wiki/IMKV)). To restore a save for a
game Ryujinx has never run, you add an entry to that index and raise
`lastPublishedId`. sigil already does this, and its notes are the best
reference: `docs/platforms/switch.md` in argosy-sigil.

- Base dir: `%APPDATA%\Ryujinx`, `~/.config/Ryujinx`, the Flatpak's
  `~/.var/app/.../config/Ryujinx`, or `portable/` next to the binary
  (`AppDataManager.cs`).
- Profiles: `<base>/system/Profiles.json`. The default user is
  `00000000000000010000000000000000` (`AccountManager.cs:17`). UIDs
  print as `High.ToString("x16") + Low.ToString("x16")` (`UserId.cs:51`),
  in the same order as Eden's legacy layout but in lowercase.

## Profiles never line up

A Switch account's UID is random per console. Eden and Ryujinx make
their own. So the same person has a different UID on every device. The
server must store saves under a **logical player**, and each device
keeps a local map like `player "you" = UID 0x...`. This is what makes
cross-device sync work. It is also where a bug writes Zelda into your
sibling's profile.

## Version mismatch

Games migrate their save format on update. A save from v1.3 may refuse
to load, or get silently upgraded, on a v1.0 install. A console client
can read the installed version through `ns`. Emulators keep update NCAs
whose version can be read with the user's keys; sigil reads
`title_version` from dumps. Store the version with every snapshot, and
warn on downgrade. **[unverified]**: whether any common game breaks
outright on a downgrade.

## Switch 2

Homebrew is early. An offline userland exploit (Gezine, July 2026) and
KaiHEN exist, with warnings about bricks and bans. Not a target for v1.
Switch 2 title IDs start with `04`.
