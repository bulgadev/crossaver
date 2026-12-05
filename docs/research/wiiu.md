# Wii U: native saves and Cemu

Researched 2026-12-05. Markers are the same as in [switch.md](switch.md):
**[source]**, **[doc]**, **[unverified]**.

## Save layout

The Wii U is simpler than the Switch: a save is a plain folder on a
filesystem, not a container.

```
/vol/storage_mlc01/usr/save/<high>/<low>/
    meta/              meta.xml (declares common_save_size, account_save_size)
    user/common/       shared by every account on the console
    user/8000000X/     one folder per account, by persistent ID
```

`<high>/<low>` are the two 8-hex halves of the title ID: `00050000` for a
game, `00050002` for a demo. Mario Kart 8 is `00050000/1010ec00`. Persistent
IDs are `80000001` and up, one per account on that console. **[doc]**:
[argosy-sigil `docs/platforms/wiiu.md`](https://github.com/rommapp/argosy-sigil/blob/main/docs/platforms/wiiu.md),
[cemu.cfw.guide](https://cemu.cfw.guide/ftp/transferring-save-data).

`meta.xml` tells you where a game keeps its data. A game that declares a
common size and no account size keeps everything in `user/common/`, and
vice versa. sigil checked this against live Cemu saves.

Games installed to USB keep their saves on `storage_usb01` with the same
tree. **[unverified]**: confirm against SaveMii's source.

## Cemu

Cemu copies the console layout under its `mlc01/` folder:
`mlc01/usr/save/<high>/<low>/user/<persistentId>/`. Accounts are listed in
`mlc01/usr/save/system/act/<persistentId>/account.dat`, which holds
`PersistentId` and `MiiName`. Old Cemu builds (before 1.15.19) only
supported `80000001`. **[doc]**

Because the trees match, a console-to-Cemu transfer copies folders and
renames the persistent-ID folder. You don't convert anything.

**Cemu on Android** is a community fork (SSimco's port, package
`info.cemu.cemu`) that the main project hasn't merged. Saves are under
`mlc01/usr/save` inside whatever data folder the user picked during
setup. sigil lists it as verified on device. **[doc]**

## SaveMii

The manual tool. Backups go to `sd:/wiiu/backups/<titleid>/<slot>/`,
with up to 256 slots per title. A GBAtemp tutorial shows importing Cemu
saves by putting them in a slot. **[doc]**

## Aroma plugins: the hook we want

Aroma (Beta-26, 2026-04-19) loads plugins built with the Wii U Plugin
System (WUPS). Current hooks, from `include/wups/hooks.h` at commit
`0e26d9f` (2026-05-03) of
[wiiu-env/WiiUPluginSystem](https://github.com/wiiu-env/WiiUPluginSystem):
**[source]**

| Macro | Comment in source |
|---|---|
| `INITIALIZE_PLUGIN` / `DEINITIALIZE_PLUGIN` | plugin load and unload |
| `ON_APPLICATION_START` | "Called when an application gets started" |
| `ON_RELEASE_FOREGROUND` | "Called when a foreground is going to be released" (HOME menu opens) |
| `ON_ACQUIRED_FOREGROUND` | "Called when a foreground is acquired" |
| `ON_APPLICATION_REQUESTS_EXIT` | "Called when an application wants to exit" |
| `ON_APPLICATION_ENDS` | "Called when an application ends" |

The hook list also includes `WUPS_LOADER_HOOK_INIT_WUT_SOCKETS`, so
plugins get wut's socket layer. Note that the public docs site
(last generated 2019) shows an older hook set (`ON_APPLICATION_ENDING`,
`ON_APP_STATUS_CHANGED`). The header is the source of truth.

Unlike the Switch, this gives us start and exit hooks for free.
A plan for the plugin:

1. `ON_APPLICATION_START` for a game: pull the newest snapshot and write
   it to the save folder before the game reads it. This blocks boot, so
   it needs a short timeout and must fall back to the local save.
2. `ON_APPLICATION_ENDS`: mark the title dirty and record a fingerprint
   of the save.
3. The Wii U Menu is itself an application, so `ON_APPLICATION_START`
   fires when you return to it. Upload the dirty saves then. This avoids
   doing network I/O in an exit path whose environment we don't control.

Open **[unverified]** items, all needing hardware:

- Can a plugin read and write `/vol/storage_mlc01/usr/save/...` for any
  title, or only the running one? Full MLC access probably needs libmocha,
  the client library for Aroma's Mocha module.
- Does networking work in `ON_APPLICATION_START`, early enough to pull?
- How long can `ON_APPLICATION_START` block before the game or the
  watchdog misbehaves?
- Does the game cache its save in memory and flush it at
  `ON_APPLICATION_REQUESTS_EXIT`, so that reading in `ON_APPLICATION_ENDS`
  is safe?
- The plugin runs inside the game's address space. A crash takes the game
  down. Keep it small and do the heavy work in a background thread with a
  bounded queue.

## Wii and GameCube

Out of scope for v1. For reference, Wii saves exported from a console are
encrypted `data.bin` files. Dolphin imports and exports them, and sigil
has layouts for both. Adding them later means a vWii story, which is a
separate project.
