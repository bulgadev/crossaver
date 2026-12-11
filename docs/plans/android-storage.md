# Plan: reaching emulator saves on Android

Status: steps 1 and 5 are built and tested in Go, against a fake storage
and an in-process root helper.
Both still need a run on a real phone.

## The problem

The Android app reads saves through plain file paths, using All Files
Access (`MANAGE_EXTERNAL_STORAGE`). That only reaches shared storage.
Many emulators keep their data in private storage, and there the app
can't see a thing, so for those users it does nothing.

Private storage is two separate walls, and different tools get through
each one.

| Where the emulator saves | Plain app | Emulator's DocumentsProvider | Shizuku | Root |
|---|---|---|---|---|
| Shared storage (a folder the user picks) | yes, works today | not needed | yes | yes |
| `Android/data/<pkg>` | no on Android 11+, even with All Files Access | yes | yes, the shell user can read it | yes |
| `/data/data/<pkg>` (internal) | no | yes | no | yes |

## Where each emulator stands

| Emulator | Storage | Way in for a normal user |
|---|---|---|
| Eden and the yuzu forks | private | DocumentsProvider, `features/DocumentProvider.kt` **[source]** |
| Dolphin | private | DocumentsProvider, `features/DocumentProvider.kt` **[source]** |
| Azahar, Citra, Lime3DS | a folder the user picks (SAF) | works today if that folder is in shared storage |
| PPSSPP | a memstick folder the user picks (SAF) | works today if that folder is in shared storage |
| RetroArch | shared storage, or WebDAV Cloud Sync | works today |
| Ryujinx, Kenji-NX | **[unverified]** | unknown |
| AetherSX2, NetherSX2 | **[unverified]** | unknown |

A DocumentsProvider is the emulator publishing its own data folder to
the system file picker. When the user picks that entry, crossaver gets
a persisted read/write grant to the private folder, with no root, no
Shizuku and no All Files Access.

## Step 1: a storage layer the Go engine doesn't own (built)

This is the foundation for everything below, and the bulk of the work.
What shipped is described in
[android-app.md](../android-app.md#how-the-app-reaches-folders). It
differs from the plan below in two ways. Instead of an interface passed
to every layout, `internal/vfs` mounts a tree under a virtual path. And
All Files Access stays, but is only asked for when an emulator uses a
path.

Today `StorageHelper.treeUriToFilePath` turns a picked folder into a
path, which only works for `com.android.externalstorage.documents`. A
provider's tree URI (for example Eden's) has no path at all.

- Define a filesystem interface in Go covering what the engine uses
  (list, stat, open, create, rename, remove, mkdir). Route every direct
  `os.*` and `filepath.Walk` call in `internal/savefs` and the layout
  detectors in `internal/agent` (`yuzu.go`, `dolphin.go`, `ppsspp.go`,
  `pcsx2.go`, `cemu.go`, `retroarch.go`) through it. The OS version
  stays the default, so the PC agent doesn't change.
- Implement the interface in Kotlin on top of `DocumentsContract`, and
  pass it into `mobile/` through gomobile.
- Atomic replace becomes write a temp document, then
  `DocumentsContract.renameDocument`. Not every provider supports
  rename, so fall back to overwriting in place after backing up the old
  file next to it, and recover from that backup the way
  `Files.Replace`/`RecoverFiles` does today.
- Store folders as tree URIs with `takePersistableUriPermission`, not as
  paths. Keep path-based folders working for existing installs.
- In the picker flow, tell the user to pick the emulator's entry in the
  sidebar (Eden, Dolphin) and not a folder under internal storage.
- Once every supported emulator works through SAF, drop All Files
  Access. It's a Play Store review problem anyway.

Test on a real phone with Eden and Dolphin, including a provider that
refuses rename.

## Step 2: detect the wrong location and guide the fix

For emulators that let the user choose their data folder (Azahar,
PPSSPP, RetroArch, maybe NetherSX2), detect when it sits somewhere
crossaver can't reach and show the exact steps to move it, per
emulator. For anything we can't reach at all, say so plainly instead
of failing silently.

## Step 3: custom folders and scanning

Gets past the supported-emulator list.

- A "custom folder" type. The user picks any folder, crossaver syncs it
  as one unit, and files match across devices by their path inside it.
  No guessing which game a file belongs to, since per-game identity is
  what the conflict rule depends on and a scanner can't know it.
- A scanner that walks a picked tree and suggests likely save folders
  by file extension (`.srm`, `.sav`, `.gci`, `.ps2`, `.mcd`, and so on)
  and by known folder names.
- Server and panel need to show custom folders as their own kind of
  game line.

Builds on the step 1 storage layer, so custom folders work through
SAF too.

## Step 4: Shizuku (advanced)

For emulators with no DocumentsProvider that save to
`Android/data/<pkg>`. Shizuku runs as the shell user, which can read
and write `Android/data` on current Android versions **[unverified on
Android 15+]**. Implement it as another backend of the step 1
interface, using a Shizuku user service. Opt-in, behind an "Advanced"
section.

## Step 5: root (advanced, built early)

Built ahead of steps 2 to 4, for NetherSX2 on a rooted phone. It's a Go
helper run with su rather than file calls through `su` one at a time; see
[android-app.md](../android-app.md#root). Still needs a run on a phone.

The only way into `/data/data/<pkg>` for emulators with no provider. Files
written into another app's folder take that folder's owner and SELinux
label.

## Step 6 (in parallel): upstream DocumentsProviders

For emulators found in the table above with private storage and no
provider, send a pull request adding one. Eden's and Dolphin's are
about 150 lines each and can be adapted. This helps every app that
reads saves, not only crossaver.

## Docs to update as this lands

- [android-app.md](../android-app.md): setup steps, the picker
  instructions, and the permissions the app asks for.
- [emulators.md](../emulators.md): Android storage locations per
  emulator, with sources.
- [roadmap.md](../roadmap.md): move finished steps out.
