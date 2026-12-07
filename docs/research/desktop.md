# Desktop agent on Linux, macOS and Windows

Researched 2026-12-05. The agent already compiles for all three systems,
and its emulator paths and process checks have per-OS code. What's
missing is everything that makes it feel like an app instead of a command
line tool.

## How others shape a background sync app

**Syncthing** is the reference. It's a headless daemon with a web UI on
localhost, and native wrappers add the rest. SyncTrayzor (Windows)
embeds the web UI in a window, and its author chose embedding so "the
user will see improvements and changes that the Syncthing team make to
the UI straight away". The cost is about 40 MB for the embedded browser.
Syncthing Tray (cross-platform) shows status and notifications in a
tray icon, and opens the normal web UI in the user's browser.

For us, the web panel already exists and lives on the server, hosted or
self-hosted. So the agent doesn't need a UI of its own. It needs:

- a **tray or menu-bar icon**: status, Sync now, Pause, Open panel, Quit;
- **notifications** for conflicts and errors only;
- **start at login**;
- an **installer** for each OS.

Everything else (bindings, history, conflicts) happens in the panel.
That's one UI to design and maintain, not two.

## Tray icon

| Library | Notes |
|---|---|
| `fyne.io/systray` | The usual choice. A fork of getlantern/systray without GTK. It needs cgo on macOS and Linux, and on macOS the binary has to be inside an app bundle. |
| `gogpu/systray` | Pure Go (Shell_NotifyIconW, NSStatusBar, D-Bus StatusNotifierItem). Very young: 21 stars, last push June 2026. |

cgo means building on each OS rather than cross-compiling from one
machine. GitHub Actions has runners for all three, so that's a CI
detail, not a blocker. On Linux, GNOME hides tray icons without an
extension, so on Linux the agent must still be fully usable without its
tray (notifications plus the panel).

## Running in the background

Emulator saves live in the user's home folder, so the agent must run as
**the logged-in user**, not as a system service:

| OS | Mechanism |
|---|---|
| Windows | A per-user startup entry (the Run key or the Startup folder). A Windows service runs as another account and can't see `%AppData%` cleanly. |
| macOS | A LaunchAgent, or a login item registered by the app. |
| Linux | A systemd user unit, plus an XDG autostart entry for desktops without systemd user sessions. |

`kardianos/service` covers systemd, launchd and Windows services, and has
a `UserService` flag. Its own notes say Windows has no user-service mode,
and that user-service behaviour on launchd and systemd needed more
testing. That's thin for something we only need in one shape, so writing
the three small per-OS start-at-login mechanisms ourselves is simpler and
clearer.

## Knowing when to sync

What exists today:

- **Process detection**: `/proc` on Linux, `tasklist` on Windows, `ps`
  on macOS, checked on a timer.
- **Hash cache** by size and modification time.

Worth adding:

- **Watch the save folders** (fsnotify: inotify, FSEvents,
  ReadDirectoryChangesW). After a save changes and the emulator is
  closed, sync within seconds instead of waiting for the next timer tick.
- **Sync on emulator exit**: when the process disappears, sync right
  away. That's when people expect it.

## Signing and installing

Unsigned binaries are where "normies" give up:

- **macOS** (Sequoia): an unsigned or un-notarized app no longer opens
  with Control-click → Open. People have to go to System Settings →
  Privacy & Security → Open Anyway, within an hour of the first attempt,
  and enter an admin password. A notarized app with a Developer ID
  signature opens normally. That needs the Apple Developer Program,
  historically $99 a year. The 2026 price isn't confirmed.
- **Windows**: Microsoft's Artifact Signing (formerly Trusted Signing)
  costs $9.99 a month for 5,000 signatures. Individuals are only eligible
  in the USA and Canada, per Microsoft Learn. Organisations can be in the
  USA, Canada, the EU or the UK. Sources disagree, so check the current
  page. Even signed, SmartScreen builds reputation over time, so the
  first releases will still warn. A traditional certificate costs about
  $130 to $1,000 a year, and since February 2026 certificates last at
  most a year.
- **Linux**: no signing gate. Ship a tarball, a `.deb` and an AppImage.
  A Flatpak would need filesystem permissions for every emulator's
  folder, which works against its sandbox.

## Proposed shape

One binary, `crossaver`, per OS:

- `crossaver` with no arguments starts the agent and its tray icon. The
  existing subcommands (`pair`, `detect`, `sync`) stay for scripts and
  for Linux servers.
- **Pairing opens the browser** at `<server>/link?code=…`. If you're
  logged in, it's one click to approve. No code to copy.
- **The installer adds start-at-login**, and the tray has a toggle for it.
- Releases: a Windows installer, a macOS `.dmg` holding a `.app`, and
  Linux `.deb`, AppImage and tarball, built by CI on all three OSes.
  Signing comes once there's budget, and the README says plainly what to
  expect until then.

## Sources

- Syncthing wrappers: [SyncTrayzor](https://github.com/canton7/SyncTrayzor),
  [its forum thread](https://forum.syncthing.net/t/synctrayzor-windows-host-for-syncthing-installer-auto-start-built-in-browser-tray-icon-folder-watcher-and-more/2011?page=10),
  [Syncthing Tray](https://martchus.github.io/doc/syncthingtray/README.html)
- Tray: [fyne-io/systray](https://github.com/fyne-io/systray),
  [gogpu/systray announcement](https://dev.to/kolkov/we-built-a-pure-go-system-tray-library-because-every-alternative-requires-cgo-gogpu-may-2026-3h2i)
- Services: [kardianos/service docs](https://pkg.go.dev/bitbucket.org/kardianos/service2beta),
  [Debian source of service_darwin.go](https://sources.debian.org/src/golang-github-kardianos-service/1.2.4-2/service_darwin.go)
- macOS Gatekeeper: [mjtsai](https://mjtsai.com/blog/2024/07/05/sequoia-removes-gatekeeper-contextual-menu-override),
  [iDownloadBlog](https://www.idownloadblog.com/2024/08/07/apple-macos-sequoia-gatekeeper-change-install-unsigned-apps-mac/),
  [Eclectic Light](https://eclecticlight.co/2024/10/01/living-without-notarization/)
- Windows signing: [Microsoft Learn: code signing options](https://learn.microsoft.com/en-us/windows/apps/package-and-deploy/code-signing-options),
  [pricing summary](https://licenseseat.com/azure-trusted-signing),
  [Q&A on individual signups](https://learn.microsoft.com/en-us/answers/questions/5595324/i-signed-up-to-generate-certificates-to-sign-my-co),
  [certificate prices 2026](https://onesign.sg/blog/industry-news/code-signing-certificate-prices-2026)
