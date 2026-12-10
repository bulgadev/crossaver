# Android app

The Android client (`android/`) is a native Kotlin + Jetpack Compose app backed
by crossaver's Go sync engine and emulator layouts (`mobile/`), compiled into an
AAR with `gomobile bind`.

## Supported emulators

| Emulator | Platform | What to pick |
|---|---|---|
| Eden, Citron, Sudachi, yuzu | Nintendo Switch | User folder containing `nand/` |
| Kenji-NX, Ryujinx | Nintendo Switch | User folder containing `bis/` and `system/` |
| Cemu | Wii U | Data folder containing `mlc01/` (or `mlc01/` itself) |
| Dolphin | GameCube & Wii | User folder containing `GC/` (GCI Folder) and `Wii/` |
| PPSSPP | PSP | Folder containing `PSP/SAVEDATA/` (or `SAVEDATA/` itself) |
| Azahar, Citra, Lime3DS | Nintendo 3DS | User folder containing `sdmc/` |
| NetherSX2, AetherSX2 | PlayStation 2 | User folder containing `memcards/` (Folder Memory Cards) |
| RetroArch | Multi-system | Saves folder (or use RetroArch's built-in WebDAV Cloud Sync) |

## Setup on a phone or Android handheld

1. Install `crossaver.apk` from the downloads page or GitHub Releases.
2. Grant **All Files Access** so crossaver can read and atomically replace saves
   in your emulator folders.
   - On Android 11+, configure each emulator to keep its user data folder
     outside `Android/data/` (for example `/storage/emulated/0/Eden` or
     `/storage/emulated/0/Dolphin`), where Android permits direct file access.
3. Tap **Link device**. crossaver opens your server's `/link` page in a browser
   tab; approve the code, then tap **Return to crossaver**.
4. In the **Emulators** tab, tap **Auto-detect** or add each emulator folder
   manually (with live profile and save detection).
5. Tap **Sync now**. On the first sync, any newly discovered profile appears on
   your server's **Devices** page; assign it to a player once, then sync again.
6. Optional: add the **Sync saves** Quick Settings tile to sync in one tap right
   after closing an emulator, or enable periodic background sync in **Settings**.

## Building

Requires Docker (no local Android SDK/NDK needed):

```sh
make android
```

This builds `mobile/` into `android/app/libs/crossaver-core.aar` via `gomobile`
and outputs `android/crossaver.apk`.

To sign a release APK with your own keystore, pass `ANDROID_KEYSTORE_PATH`,
`ANDROID_KEYSTORE_PASSWORD`, `ANDROID_KEY_ALIAS` and `ANDROID_KEY_PASSWORD` to
Gradle.
