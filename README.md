# crossaver

Play a game on your Switch, keep going in Eden on your PC, finish it on
the Switch again. crossaver keeps one save history per game and per
player, across real consoles and their emulators, on the public server
or one you run yourself.

It works with the Nintendo Switch and Wii U and their emulators Eden (and
the other yuzu forks), Ryujinx and Cemu. It also syncs Dolphin, PPSSPP,
Azahar, PCSX2 and NetherSX2, Mupen64Plus FZ, and RetroArch (through its
built-in WebDAV Cloud Sync by default, or through the PC agent). The PC
agent covers emulators on a computer, and the Android app covers phones
and handhelds.

![A game in the crossaver panel: the Switch and the Steam Deck both
played since the last sync, so it asks which save to keep](docs/images/conflict.png)

```
   Switch app ──┐                         ┌── PC agent (Eden, Ryujinx, Cemu)
 Wii U plugin ──┴─▶  crossaver-server  ◀──┤
                     history, conflicts,  └── Android app
                     web panel
```

## What it does

- **Moves saves between consoles and emulators without converting
  anything.** A Switch save and an Eden save are the same bytes in
  different folders, and so are a Wii U save and a Cemu save. crossaver
  knows the folders.
- **Never overwrites progress it hasn't stored.** If two devices both
  played since they last synced, you get a conflict in the web panel
  with both saves side by side, and you pick one. Nothing is deleted, and
  any old version can be restored.
- **Writes saves all-or-nothing.** On the Switch, a restore goes through
  the save's own journal and is committed in one step. Elsewhere, the new
  save is staged next to the old one and swapped in. A crash or a dropped
  connection leaves the old save as it was.
- **Works from a browser too.** Upload a save from JKSV, Eden, Ryujinx,
  Cemu or SaveMii, download any version for another one, and settle
  conflicts from your phone.
- **Stays out of the way.** The PC agent syncs when you close an emulator.
  The Wii U plugin syncs each time the Wii U Menu comes up. On the Switch,
  open the app and press A. On Android, tap the Sync saves tile in Quick
  Settings.

## Status

| Piece | State |
|---|---|
| Server and web panel | Works. Tested. |
| PC agent: Eden, Citron, Sudachi, yuzu, Ryujinx, Cemu, Dolphin, PPSSPP, Azahar, PCSX2, RetroArch (opt-in) | Works on synthetic installs in tests. Needs more real-world mileage. |
| Android app: the same emulators on phones, plus NetherSX2 and Mupen64Plus FZ | Works. Needs more real-world mileage. |
| RetroArch Cloud Sync (WebDAV) | Works. Tested. Default way to sync RetroArch across PC, phones and handhelds. |
| Desktop tray app | Tested on Linux. The Windows and macOS builds haven't been run yet. |
| Switch app | Builds. First hardware test pending. |
| Wii U plugin | Builds. Never run on hardware. |

Back up your saves (JKSV on the Switch, SaveMii on the Wii U) before you
point an untested piece at them.

## Quick start

Sign up on the public server at
[crossaver.bulgaaw.com](https://crossaver.bulgaaw.com), or run your own
below. The apps are at
[crossaver.bulgaaw.com/download](https://crossaver.bulgaaw.com/download).

**Server** (if self-hosting), on any machine your devices can reach:

```sh
git clone https://github.com/bulgadev/crossaver
docker build -t crossaver-server crossaver
docker run -d --name crossaver -p 8420:8420 -v crossaver-data:/data crossaver-server
docker logs crossaver        # prints a setup link
```

From the first release on, the image is also at
`ghcr.io/bulgadev/crossaver-server`, so you can skip the build.

Open the setup link from the log to create your account. To sign in
later without setting up email, run
`docker exec crossaver /crossaver-server login-link`. Email and the other
settings are in [docs/server.md](docs/server.md).

**PC**, next to your emulators: install the Windows setup or the Linux
`.deb` (or tarball), and start crossaver. The macOS `.dmg` comes with
the first release. crossaver opens the panel's link page at
crossaver.bulgaaw.com. Approve it, and it syncs from then on, starting
when you log in. To use your own server, choose
**Use your own server…** in its tray menu before linking. Then, on
the panel's Devices page, choose which player each emulator profile
belongs to. On a machine without a desktop, use `crossaver pair [server]`
and `crossaver run` instead ([docs/pc-agent.md](docs/pc-agent.md)).

The PC downloads aren't code-signed yet, so the first start asks:

- **Windows** shows "Windows protected your PC". Choose **More info**,
  then **Run anyway**.
- **macOS** refuses to open it the first time. Then open **System
  Settings → Privacy & Security** and choose **Open Anyway** next to the
  message about crossaver.

Check a download against `SHA256SUMS` on the releases page if you want to
be sure it's ours ([docs/releasing.md](docs/releasing.md#signing)).

**Switch.** Copy `crossaver.nro` to `/switch/` on the SD card. Open it from
the Homebrew Menu and press A to link to crossaver.bulgaaw.com, or Y to
type your own server's address. Then approve the code at `<server>/link`. See
[docs/switch-app.md](docs/switch-app.md).

**Wii U.** Copy `crossaver.wps` to
`sd:/wiiu/environments/aroma/plugins/`. Put
`{"server": "http://<server>:8420"}` in `sd:/wiiu/crossaver/config.json`.
The plugin only speaks plain HTTP for now, so use it with a server on
your home network. See [docs/wiiu-plugin.md](docs/wiiu-plugin.md).

**Android.** Install `crossaver.apk` (it comes with the first release,
or build it with `make android`) and tap **Link device**. Approve the
code in the browser tab it opens, then add your emulators in the
**Emulators** tab. See [docs/android-app.md](docs/android-app.md).

## How it works

Each save is described by a manifest: its files, their sizes and their
SHA-256 hashes. The server keeps, for each player and game, a history of
these snapshots. It also keeps, for each device, the snapshot that device
last synced. Every sync is one decision from four facts: what the device
has now, what it had last time, what the server has, and whether a
conflict is open. The answer is one of five actions: push, pull,
conflict, wait, or nothing to do.
[docs/sync-rule.md](docs/sync-rule.md) explains the rule and why it can't
lose progress, and a randomized test checks that it doesn't.

The consoles run a C++ port of the sync engine. The engine is compiled
natively as well, and a test drives it against the real Go server
alongside the Go engine, comparing the files on disk after every step.

## Docs

[docs/](docs/README.md) has the architecture, the protocol, the security
model, every emulator's save layout with sources, and a page per piece.

## Development

```sh
make test        # Go tests, plus the C++ engine with sanitizers and the interop test
make server      # bin/crossaver-server
make agent       # bin/crossaver
make switch      # console/switch/crossaver.nro; needs Docker
make wiiu        # console/wiiu/crossaver.wps; needs Docker
make android     # android/crossaver.apk; needs Docker
docker build -t crossaver-server .
```

Releases are built by CI from a version tag; see
[docs/releasing.md](docs/releasing.md).

The server and agent are Go (`go 1.27`), with templ and htmx for the
panel. The console code is C++17, built with devkitPro in Docker; its
native test build needs CMake and mbedTLS (`libmbedtls-dev`).

## License

[Apache License 2.0](LICENSE). See [NOTICE](NOTICE).

The Wii U plugin links three LGPL-3.0 libraries statically:
WiiUPluginSystem, libmocha and libnotifications. Their terms still apply
to the built `.wps`. Because this repository has the plugin's full source
and build files, anyone can rebuild it against modified versions of those
libraries, which is what the LGPL requires. libnx (ISC), wut (zlib) and
htmx (0BSD) are permissive, as are the server's Go dependencies (templ,
the modernc SQLite driver, go-webauthn and the modules they use: MIT,
BSD and Apache-2.0). The panel's IBM Plex fonts are under the SIL Open
Font License 1.1 (`internal/server/static/fonts/LICENSE-OFL.txt`).
Tux, on the downloads page, is by Larry Ewing, drawn with The GIMP.
