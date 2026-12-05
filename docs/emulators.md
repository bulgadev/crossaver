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
| ryujinx | Ryujinx (Ryubing) and forks | `ryujinx:<user id>` |
| cemu | Cemu | `cemu:<persistent id>` |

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
bytes reversed: `7e1d582c11e5f67596790..`. transaver uses the legacy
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

## Adding a layout

1. Implement `Emulator` (`internal/agent/emulator.go`): `Profiles`,
   `Saves`, `SaveFor`, and the process names to watch for.
2. Add it to `newEmulator` and `DefaultLocations` in `config.go`.
3. Build a synthetic install in `layouts_test.go` from the emulator's
   source, citing the files you read, and test both reading and
   `SaveFor`.
4. Add a section here.
