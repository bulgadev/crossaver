# Android app

The Android client (`android/`) is a native Kotlin + Jetpack Compose app backed
by crossaver's Go sync engine and emulator layouts (`mobile/`), compiled into an
AAR with `gomobile bind`.

## Supported emulators

| Emulator | Platform | What to pick |
|---|---|---|
| Eden, Citron, Sudachi, yuzu | Nintendo Switch | The emulator in the folder picker's menu, or the user folder containing `nand/` |
| Kenji-NX, Ryujinx | Nintendo Switch | User folder containing `bis/` and `system/` |
| Cemu | Wii U | Data folder containing `mlc01/` (or `mlc01/` itself) |
| Dolphin | GameCube & Wii | Dolphin in the folder picker's menu (use GCI Folder for GameCube) |
| PPSSPP | PSP | Folder containing `PSP/SAVEDATA/` (or `SAVEDATA/` itself) |
| Azahar, Citra, Lime3DS | Nintendo 3DS | User folder containing `sdmc/` |
| NetherSX2, AetherSX2 | PlayStation 2 | User folder containing `memcards/` (with root, found by Auto-detect) |
| Mupen64Plus FZ | Nintendo 64 | FZ's External game data location (or, with root, found by Auto-detect) |
| RetroArch | Multi-system | Saves folder (or use RetroArch's built-in WebDAV Cloud Sync) |

## Setup on a phone or Android handheld

1. Install `crossaver.apk` from the downloads page or GitHub Releases.
2. Tap **Link device**. crossaver opens your server's `/link` page in a browser
   tab; approve the code, then tap **Return to crossaver**.
3. In the **Emulators** tab, tap **Add emulator**, then **Browse**. For Eden
   or Dolphin, open the picker's menu and pick the emulator itself. For the
   others, pick the emulator's folder. **Auto-detect** finds folders in
   shared storage, and asks for All Files Access first.
4. Tap **Sync now**. On the first sync, any newly discovered profile appears on
   your server's **Devices** page; assign it to a player once, then sync again.
5. Optional: add the **Sync saves** Quick Settings tile to sync in one tap right
   after closing an emulator.

## How the app reaches folders

An emulator folder is stored one of two ways.

- **A file path**, for a folder in shared storage picked while All Files
  Access is granted, or typed in. The Go core reads it directly. Paths are
  faster, and a pull swaps the save in with real renames.
- **A document tree URI**, for anything else. That includes the folders
  Eden and Dolphin share through their own DocumentsProviders: both keep
  their data in app-private storage, which no path reaches on Android 11
  and later, even with All Files Access. The app takes a lasting grant on
  the tree and drops it when the last emulator using it is removed.

- **A root folder**, `root:/data/...`, found by **Auto-detect** on a rooted
  device. For emulators that keep saves in private storage and share them
  no other way, such as NetherSX2.

All Files Access is only asked for when an enabled emulator uses a path.

For a tree, the Go core (`mobile/storage.go`) mounts the URI under
`/crossaver-tree/<hash>` with `internal/vfs`, so the layouts and savefs
build paths as usual. Calls under the mount go to the app's `Storage`
(`data/TreeStorage.kt`), which does them with `DocumentsContract`. What it
works around:

- SAF renames within one folder only. That's all savefs needs: a pull
  stages the new save next to the old one and swaps names.
- A provider renames onto an existing name by picking a new name
  (Dolphin adds `.1`), so the target is deleted first, and every created
  or renamed document's name is checked against the one asked for.
- Eden's provider deletes only empty folders, so folders are deleted
  depth-first.
- A provider that can't rename gets a copy, then a delete. Eden, Dolphin
  and shared storage all rename.
- Document ids are found by listing each folder on the way and cached.
  A stale id (the emulator deleted the file since) is looked up again.
- A missing file reaches Go as an exception with the message `ENOENT`,
  which `mobile` turns into `fs.ErrNotExist`. If the grant was revoked,
  the error says to add the folder again.

### Root

On a rooted device, **Auto-detect** also looks in the private folders
emulators use by default (`RootPaths` in `mobile/mobile.go`; a `*` matches
app variants such as Mupen64Plus FZ Pro). With Magisk, the root manager
asks to allow crossaver the first time. KernelSU and APatch hide su from
apps they haven't allowed, so there crossaver has to be allowed in the
manager first; the app checks again when it comes back to the front. If
root is denied or the helper fails, the banner shows su's error.

Root folders are read by a helper, `cmd/crossaver-root`, built as a plain
executable for each ABI and packaged as `libcrossaverroot.so`, so Android
installs it next to the app's native libraries, where su can run it.
`internal/rootfs` speaks to it over its stdin and stdout, and `mobile`
mounts that under `/crossaver-root`. Files the helper creates take the
owner, permissions and SELinux label of the folder they're created in;
without that, the emulator couldn't read a save root wrote. If the root
manager ends the session, or Android kills the helper while the app is
in the background, the next call starts it again. A call that only reads
is tried once more on the new helper; one that changes files isn't, since
it may have happened.

su may start the helper inside the app's mount namespace, where Android 11
and later hide other apps' `/data/data` folders. The helper reads every
path under `/proc/1/root`, init's view of storage, when it can.

## Building

Requires Docker (no local Android SDK/NDK needed):

```sh
make android
```

This builds `mobile/` into `android/app/libs/crossaver-core.aar` via `gomobile`
and outputs `android/crossaver.apk`.

Without a keystore, the APK is signed with the debug key in the
`crossaver-android-home` Docker volume, made on the first build. Keep the
volume: Android won't update an app signed with a different key, so a new
key means uninstalling the app (and its settings) first.

To sign a release APK with your own keystore, pass `ANDROID_KEYSTORE_PATH`,
`ANDROID_KEYSTORE_PASSWORD`, `ANDROID_KEY_ALIAS` and `ANDROID_KEY_PASSWORD` to
Gradle.
