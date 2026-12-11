# Emulator save layouts

The PC agent reads and writes saves in each emulator's own folders, so the
emulators need no plugins or settings. This page describes each layout as
the agent understands it, and where that understanding comes from. The
code is in `internal/agent`, one file per layout, and
`internal/agent/layouts_test.go` builds a synthetic install of each one.

Each layout maps its folders onto the two areas of a snapshot (see
[protocol.md](protocol.md#the-manifest)). Moving a save between a console
and an emulator, or between two emulators, is that mapping and nothing
more: the save files themselves are byte-identical everywhere.

| Layout | Emulators | Profile id sent to the server |
|---|---|---|
| yuzu | Eden, Citron, Sudachi, yuzu | `<flavor>:<user id, legacy spelling>` |
| ryujinx | Ryujinx (Ryubing), Kenji-NX and forks | `<flavor>:<user id>` |
| cemu | Cemu | `cemu:<persistent id>` |
| dolphin | Dolphin (GameCube GCI folders and Wii NAND) | `dolphin:default` |
| ppsspp | PPSSPP | `ppsspp:default` |
| azahar | Azahar, Citra, Lime3DS | `<flavor>:default` |
| pcsx2 | NetherSX2, AetherSX2, PCSX2 | `<flavor>:default` |
| mupen64plusfz | Mupen64Plus FZ (Android) | `mupen64plusfz:default` |
| retroarch | RetroArch (opt-in; WebDAV is default) | `retroarch:default` |

Profile ids carry the emulator's name, so Eden and Ryujinx on the same PC
are separate profiles with separate sync positions, even when they use
the same user id. Each is bound to a player in the panel once.

## yuzu family

Source: Eden, `src/core/file_sys/savedata_factory.cpp` and
`src/core/hle/service/acc/profile_manager.cpp`.

```
nand/user/save/
  0000000000000000/<UID>/<TitleID>/            account   (legacy)
  0000000000000000/<32 zeros>/<TitleID>/       device    (legacy)
  account/<UID raw>/<TitleID & ~0xFF>/0/       account   (newer)
  device/<TitleID & ~0xFF>/0/                  device    (newer)
nand/system/save/8000000000000010/su/avators/profiles.dat
```

**Two layouts.** Newer builds use the second pair of paths, but still read
the legacy one when the newer folder doesn't exist. The agent does the
same: for each game it uses the newer folder if present, and otherwise the
legacy one. A save for a game the emulator has never seen goes into the
legacy folder, which every build reads.

**Two spellings of one user.** A user id is 128 bits. The legacy folder
name prints it as a number, high 64 bits first, in uppercase:
`EC573727F509799675F6E5112C581D7E`. The newer name prints the 16 bytes in
memory order, in lowercase, which on a little-endian machine is the same
bytes reversed: `7e1d582c11e5f67596790..`. crossaver uses the legacy
spelling everywhere. `TestUIDSpellings` checks the conversion both ways.

**Profiles.** `profiles.dat` has 16 bytes of header, then 8 entries of
0xC8 bytes. Each entry has the user id (16 raw bytes) at 0x00 and the
nickname (32 bytes, UTF-8, NUL padded) at 0x28. All-zero entries are
empty slots.

**Device saves** belong to no user. A game with only a device save (some
games keep everything there) is synced under each profile that has a
binding, because on a console every user sees it.

## Ryujinx

Source: Ryujinx (Ryubing), `src/Ryujinx/Common/ApplicationHelper.cs`, and
LibHac's `SaveDataIndexer`.

```
bis/user/save/<save id, 16 hex>/0/     committed copy, synced
bis/user/save/<save id, 16 hex>/1/     working copy, never read
bis/system/save/8000000000000000/0/imkvdb.arc    the save index
system/Profiles.json
```

Ryujinx names save folders by an id that its emulated save index hands
out, not by the game. To find a game's folder, the agent reads the index:

```
header   "IMKV"  u32 reserved  u32 entry count
entry    "IMEN"  u32 key size  u32 value size  key  value
key      u64 program id @0x00, user id high @0x08, low @0x10, u8 type @0x20
value    u64 save id @0x00, u8 space @0x18, u8 state @0x19
```

All integers are little-endian. The agent uses entries with type 1
(account) or 3 (device), space 1 (user), and a state other than 3
(being deleted). Account entries become saves, and the game's device
entry, if any, rides along as the device area. The parser refuses
anything that doesn't add up: bad magic, an entry running past the end of
the file, or a key or value too short to hold the fields above.

**Not handled yet:** a game Ryujinx has never run has no index entry, so
there's no folder to write to. Creating one means writing the index the
way LibHac does, and raising its last-published id. That will come once
it's tested against Ryujinx itself. Until then the agent reports "not on
disk yet; start the game once in the emulator", and the next sync after
that works.

**Profiles.** `system/Profiles.json`, in snake case:
`profiles[].user_id` (32 hex, high half first) and `profiles[].name`. The
default user is `00000000000000010000000000000000`.

## Cemu

Source: the console's own layout, which Cemu copies (see
[research/wiiu.md](research/wiiu.md)). Not yet checked against a real
Cemu install.

```
mlc01/usr/save/<high>/<low>/user/<persistent id>/   account
mlc01/usr/save/<high>/<low>/user/common/            device
mlc01/usr/save/<high>/<low>/meta/                   not synced (Cemu writes it)
mlc01/usr/save/system/act/<persistent id>/account.dat
```

`<high>` is `00050000` for games and `00050002` for demos. Persistent ids
look like `80000001`. `account.dat` is `key=value` text, and the Mii name
is `MiiName=` followed by UTF-16 big-endian in hex.

These paths depend only on the title id, so the agent can write a save
for a game Cemu has never run.

## Dolphin

Source: Dolphin `Source/Core/Core/HW/EXI/EXI_DeviceMemoryCard.cpp` and
`Source/Core/Common/NandPaths.cpp`.

```
GC/<Region>/Card A/*.gci                     GameCube GCI folder saves -> gc:<GAMEID>
Wii/title/<high8>/<low8>/data/               Wii NAND saves            -> wii:<HIGH8>-<LOW8>
```

For GameCube, the 6-byte ASCII GameID (4-byte game code + 2-byte maker code,
such as `GALE01`) is read from the `.gci` header, and all `.gci` files for the
same game are grouped onto `gc:<GAMEID>` with manifest paths
`account/<Region>/Card A/<file>.gci`. For Wii, categories `00010000`,
`00010001`, and `00010004` map their `data/` folder onto `account/`.

## PPSSPP

Source: PPSSPP `Core/HLE/sceUtility.cpp`.

```
PSP/SAVEDATA/<GameID><SlotSuffix>/           account/<SaveDir>/<file> -> psp:<GameID>
```

Subdirectories whose names start with a 9-character PSP product code (four
letters + five digits, e.g. `ULUS10041DATA00`) are grouped by that prefix onto
one `psp:<GameID>` line. When `PARAM.SFO` is present, its `TITLE` field is
reported as the display title.

## Azahar, Citra and Lime3DS

Source: Azahar/Citra `src/core/file_sys/archive_sdmc.cpp`.

```
sdmc/Nintendo 3DS/<id0>/<id1>/title/<high8>/<low8>/data/00000001/   account -> 3ds:<HIGH8>-<LOW8>
```

Categories `00040000` (games/apps) and `00040002` (demos) are scanned. When no
`<id0>/<id1>` folder exists yet, new pulls are written under the default
all-zero IDs.

## NetherSX2, AetherSX2 and PCSX2

```
memcards/<Card>.ps2/<SaveDir>/               account/<Card>.ps2/<SaveDir>/<file> -> ps2:<SERIAL>
```

memcards/<Card>.ps2                          account/<Card>.ps2 -> ps2:CARD-<CARD>
```

Folder Memory Cards (directories inside `memcards/`) sync per game: save
folders containing a PS2 product serial (`SLUS-20312`, `SLES-53336`,
`SLPS-25052`, etc.) are grouped by serial onto `ps2:<SERIAL>`. The
game's title comes from the `icon.sys` in its folder, the name the PS2
browser shows.

A single-file card, the default in all three, is an image of the whole
card, so it syncs whole: `Mcd001.ps2` is `ps2:CARD-MCD001`. Devices that
play from the same card name share one line, so playing different games
on two of them between syncs is a conflict. A pull only writes a card file
with the same id, directly in `memcards/`.

The card's title names the games on it, such as `Mcd001 · SHADOW OF THE
COLOSSUS, Persona 3 FES and 2 more`, so the panel says what the card
holds. `internal/ps2mc` reads the card image's filesystem for this: the
root folder's save folders and each one's `icon.sys` title (Shift-JIS,
full-width letters folded), leaving out the console's own `B?DATA-SYSTEM`
folders. A save without an `icon.sys` shows its serial. It follows Ross
Ridge's [card format notes](https://www.ps2savetools.com/ps2memcardformat.html)
and is tested against a card made by mymcplus. A card it can't read is
`Memory card Mcd001`.

Emulators create cards unformatted, every byte `0xFF`, and the game
formats one when it first saves. Such a card holds nothing, so it isn't
synced or counted by Auto-detect: on a new device, the server's card is
pulled over it instead of conflicting with it.

NetherSX2 keeps its data in `Android/data/xyz.aethersx2.android/files`
([NetherSX2 FAQ](https://github.com/Trixarian/NetherSX2-patch)), which
only root reaches on Android 11 and later. Builds patched to use
`/storage/emulated/0/NetherSX2` don't need root.

## Mupen64Plus FZ

Source: mupen64plus-ae `GamePrefs.java` (`getGameDataPath`,
`SRAM_DATA_DIR`), `AppData.java`, `CoreService.java`
(`copyGameContentsFromSdCard`, `copyGameContentsToSdCard`).

```
GameData/<header> <country> <MD5>/SramData/   account/<file> -> n64:<MD5>
GameData/<MD5>/SramData/                      (on storage that can't hold the long name)
```

`<MD5>` is the ROM's MD5 in uppercase hex. `SramData/` holds the in-game
saves (`.eep`, `.sra`, `.fla`, `.mpk`); save states and screenshots sit
beside it and don't sync.

FZ keeps game data in its private files folder. With **Settings, Data,
Game data storage location** set to External, it copies a game's folder
in from **External game data location** when the game starts and back when
it exits, so that folder, picked as a document tree, is the one to sync.
With Internal storage, only root reaches it
(`/data/data/org.mupen64plusae.v3.fzurita/files`, or `.fzurita.pro` for
the paid build).

FZ names a new game's folder after the ROM header, which crossaver doesn't
know, so a game has to start once on a device before it can take a save.
The "flat" game data option, which puts every game's files in `GameData/`,
isn't supported.

## RetroArch (opt-in)

Source: RetroArch `network/cloud_sync/webdav.c`, `tasks/task_cloudsync.c`,
and `retroarch.cfg` (`savefile_directory`).

RetroArch's built-in WebDAV Cloud Sync (`/webdav/retroarch/`) is the default
way to sync RetroArch saves; see [retroarch.md](retroarch.md). The PC agent
also provides an opt-in `retroarch` layout (`"retroarch": true` or an
explicit `emulators` entry) that reads `savefile_directory` from
`retroarch.cfg` (defaulting to `<dir>/saves`) and groups files sharing a
relative stem (such as `mGBA/Game.srm` and `mGBA/Game.rtc`) onto the same
`retroarch:<id>` game lines used by WebDAV.

## Adding a layout

1. Implement `Emulator` (`internal/agent/emulator.go`): `Profiles`,
   `Saves`, `SaveFor`, and the process names to watch for.
2. Add it to `newEmulator` and `DefaultLocations` in `config.go`.
3. Build a synthetic install in `layouts_test.go` from the emulator's
   source, citing the files you read, and test both reading and
   `SaveFor`.
4. Add a section here.
