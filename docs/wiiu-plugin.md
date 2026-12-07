# Wii U plugin

`console/wiiu` is an Aroma plugin (`crossaver.wps`) that syncs the Wii U's
saves in the background. It runs the shared
[console core](console-core.md).

**Status: builds, never run on hardware.** Everything below follows
Aroma's headers, wut and SaveMii's source, but nobody has tried it on a
console yet. Back up your saves with SaveMii before trying it.

| File | What it does |
| --- | --- |
| `main.cpp` | Plugin metadata and hooks. Starts the worker when the Wii U Menu starts, and stops it before anything else runs. |
| `sync.*` | The worker thread: pairing, accounts, finding saves, syncing, notifications. |
| `wiiu_store.*` | `FolderStore` with the two extra steps the Wii U needs: file modes and a volume flush. |

## Building

```sh
cd console/wiiu
docker build -t crossaver-wiiu-build .
docker run --rm -v "$PWD/../..":/src crossaver-wiiu-build make
```

The image adds the WUPS, libmocha and libnotifications artifacts to
wiiu-env's devkitPPC image. The result is `console/wiiu/crossaver.wps`.

## Setting it up

1. Copy `crossaver.wps` to `sd:/wiiu/environments/aroma/plugins/`.
2. Create `sd:/wiiu/crossaver/config.json`:

   ```json
   {"server": "http://192.168.1.20:8420"}
   ```

3. Boot. When the Wii U Menu appears, a notification says which address
   to open and which code to type there (`open http://…/link and type
   K7QM-4XPR`). It repeats every 20 seconds until you approve it.
   The plugin then writes its token into the same file.
4. In the panel's Devices page, choose a player for each Wii U account
   (`Wii U · <Mii name>`).

After that there's nothing to do. Saves sync each time the Wii U Menu
starts. Notifications report what was pushed or pulled, plus any conflict
or error. Everything is logged to `sd:/wiiu/crossaver/log.txt`.

To unpair, delete the `token` line from `config.json`.

## When it syncs

The plugin hooks `ON_APPLICATION_START`. When the starting application is
the Wii U Menu (title `00050010-10040x00`, where x is the region), it
starts a worker thread. That happens:

- **at boot**, which pulls anything played elsewhere since, before you
  pick a game;
- **every time a game closes**, which pushes what you just played.

When a game is launched from the menu, `ON_APPLICATION_REQUESTS_EXIT`
tells the worker to stop and waits for it. The worker checks between
saves, and always finishes the save it's on. So a game never starts while
its save is half written, but a launch can wait a few seconds if a sync
is in progress.

The worker runs on its own `OSThread` with a 256 KiB stack, at a lower
priority than the menu.

## Finding saves

The plugin mounts `storage_mlc01`, `storage_usb01` and `storage_usb02`
through Mocha, using an FSA client that Mocha has unlocked. That's how
SaveMii gets full access to the save tree. Then, for each title in
`usr/save/00050000` (games) and `usr/save/00050002` (demos):

```
<volume>:/usr/save/<high>/<low>/user/<persistent id>/   account area
<volume>:/usr/save/<high>/<low>/user/common/            device area
<volume>:/usr/save/<high>/<low>/meta/meta.xml           title, not synced
```

That's the same tree Cemu copies (see [emulators.md](emulators.md#cemu)),
so a save moves between a Wii U and Cemu without any conversion.

| Identifier | Format |
|---|---|
| Game | `wiiu:<HIGH>-<LOW>`, e.g. `wiiu:00050000-101C9500` |
| Profile | `wiiu:` + the persistent id as the save folder spells it, e.g. `wiiu:80000001` |

An account that has never started a game on this console has no folder
for it, and the game is skipped for that account. The Switch app has the
same rule, for the same reason. Starting the game creates a fresh save,
and its first sync is a conflict you resolve once in the panel (keep the
server's side).

## Writing a save

Restores use `FolderStore`'s staged swap (see
[console-core.md](console-core.md#the-save-store)). The new save is
written to `user/<id>.crossaver-new` and then renamed into place. Two
Wii U steps are added, both copied from what SaveMii does after a restore
(`src/savemng.cpp`, commit `96cbdce`):

1. Before the swap, every staged file and folder gets mode `0x666` with
   `FSAChangeMode`. Files written through an unlocked client otherwise
   keep permissions a game may not be able to read.
2. After the swap, `FSAFlushVolume` makes sure the volume has written
   everything out.

The staged copy lives inside the title's save quota, next to the old
save. A save that uses more than half its quota can't be staged. That
restore fails, and the old save stays as it was.

## HTTPS

Not yet: the plugin speaks plain HTTP, and an `https://` address gets a
message saying so. Use it on the home network, or over a VPN.

The TLS code is in the core and works on the Switch, but it needs good
randomness for its keys, and devkitPro's mbedTLS for the Wii U takes it
from the system tick and `rand()`. Someone who records the traffic could
guess those. The options, none tried on hardware:

- **The system's NSSL**, which does TLS in IOSU with its own randomness.
  It accepts extra root certificates (`NSSLAddServerPKIExternal`), so
  Mozilla's set could be added. Unknown: which TLS versions and ciphers
  it negotiates with a current server.
- **IOSU's random generator**, through Mocha, as an mbedTLS entropy
  source. Unknown: which call reaches it.

## Not verified yet

- Whether Mocha mounts and the unlocked FSA client work from inside the
  Wii U Menu process. SaveMii does this as a standalone app.
- Whether renaming folders inside a save quota works through Mocha's
  devoptab, as the swap needs.
- Whether a game accepts a save folder that was created by a rename,
  owner included. SaveMii writes into the existing folder instead, and
  changes the owner only when it creates a save from scratch.
- How long `ON_APPLICATION_REQUESTS_EXIT` can block before something
  notices.
- Whether the network is ready by the time the Wii U Menu starts. The
  worker retries for up to a minute.

If the rename or the owner turns out to be a problem, the fallback is
SaveMii's approach: clear the existing folder and write into it. That
gives up the crash safety of the swap, but keeps the folder and its
owner.
