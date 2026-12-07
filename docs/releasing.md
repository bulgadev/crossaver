# Releasing

A release is built by CI from a version tag, into a draft release on
GitHub. Nothing is public until the draft is published.

```sh
git tag v0.1.0
git push origin v0.1.0
```

`.github/workflows/release.yml` then builds everything below, writes
`SHA256SUMS`, and opens a draft release with generated notes. A tag with
a dash (`v0.2.0-rc1`) is marked as a pre-release. Check the draft,
edit the notes, and publish it.

The server image is pushed to ghcr.io as soon as its job ends, before
the draft is published. A tag that turns out bad needs its image tag
deleted on GitHub as well.

## What's built

| File | What | Built by |
|---|---|---|
| `crossaver-V-windows-amd64-setup.exe` | Windows installer | `packaging/windows.sh` |
| `crossaver-V-windows-amd64.zip` | the same programs, unpacked | `packaging/windows.sh` |
| `crossaver-V-macos.dmg` | `crossaver.app`, Apple silicon and Intel | `packaging/macos.sh` |
| `crossaver-V-macos.tar.gz` | the bare program, for the command line | `packaging/macos.sh` |
| `crossaver_V_amd64.deb`, `_arm64.deb` | Debian and Ubuntu package | `packaging/linux.sh` |
| `crossaver-V-linux-amd64.tar.gz`, `-arm64` | the program, for any distro | `packaging/linux.sh` |
| `crossaver-server-V-linux-amd64.tar.gz`, `-arm64` | the server, without Docker | `packaging/linux.sh` |
| `crossaver.nro` | Switch app | `make -C console/switch` |
| `crossaver.wps` | Wii U plugin | `make wiiu` |
| `ghcr.io/bulgadev/crossaver-server` | server image, amd64 and arm64 | `Dockerfile` |

The image is tagged with the version (`0.1.0`) and its minor
(`0.1`); `latest` follows the newest release that isn't a pre-release.

The scripts run outside CI too, from the repository root, with
`VERSION` and an output folder as arguments. Each lists the tools it
needs at the top.

## The packages

**Windows.** Two programs from the same code: `crossaver.exe`, the
command line, and `crossaver-tray.exe`, built as a GUI program so the
tray (from the Start menu, or at login) opens no console window. Both
carry the icon, version and a manifest (per-monitor DPI, so the tray menu
is sharp), made with `windres` from mingw binutils. The installer is NSIS
(`packaging/windows.nsi`), per user, so there's no administrator prompt:
it installs to `%LOCALAPPDATA%\Programs\crossaver`, adds a Start menu
entry and an entry under Installed apps, and offers to start crossaver.
Uninstalling stops the tray and turns off start at login. It keeps the
config in `%APPDATA%\crossaver`, so a reinstall stays linked; unlink the
device in the panel to end it. Windows on Arm runs the amd64 build.

**macOS.** `crossaver.app` is a menu-bar app (`LSUIElement`, no Dock
icon). Its program is a universal binary of an arm64 and an amd64 build;
both need cgo for the menu-bar icon, which is why this one is built on a
Mac. It needs macOS 13, Go's minimum. The command line is the same
program: `/Applications/crossaver.app/Contents/MacOS/crossaver`, or the
tarball.

**Linux.** The program is static, so one build works on any distro. The
`.deb` installs it to `/usr/bin` with a menu entry and icon. Start at
login stays per user, from the tray. No AppImage: it would only wrap a
program that's already a single file, and building one fetches tools
and a runtime at build time. No Flatpak either: it would need
permission for every emulator's folder, which defeats its sandbox.

**Starting it.** With no arguments and no terminal (a double-click, a
menu entry, the Start menu), `crossaver` starts the tray. In a terminal,
it prints its usage. The first start opens the page that links the
computer to a server, and linking turns on start at login
([pc-agent.md](pc-agent.md#the-tray)).

## Signing

The PC downloads aren't code-signed, and that isn't planned for now: it
costs money every year (see
[research/desktop.md](research/desktop.md#signing-and-installing)). So
each OS asks once:

- **Windows**: SmartScreen shows "Windows protected your PC" on the
  installer; More info, then Run anyway. Signing alone doesn't end this:
  SmartScreen also wants a download history.
- **macOS**: the app is signed ad hoc, which Apple silicon requires to
  run anything, but not with a Developer ID, and it isn't notarized. The
  first open fails; System Settings → Privacy & Security then has Open
  Anyway. Notarizing needs the Apple Developer Program.
- **Linux**: nothing asks.

`SHA256SUMS` on the release lists every file's hash, so a download can
be checked against it (`sha256sum -c SHA256SUMS --ignore-missing`). It
proves the file matches what CI built, but not who built it.

## Not done yet

- Updates: a new version is a new download. The tray doesn't check for
  one.
- Windows notifications: a toast needs an app identity, which the
  installer could register (see [pc-agent.md](pc-agent.md#the-tray)).
- A Windows arm64 build. `windres` from mingw binutils only targets x86.
