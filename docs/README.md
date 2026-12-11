# crossaver docs

## Setting it up

- [server.md](server.md): running the server, its settings, the data
  folder and the panel.
- [pc-agent.md](pc-agent.md): the `crossaver` command, its tray, start
  at login, its config, and what a sync pass does.
- [android-app.md](android-app.md): the Android app (Kotlin + Compose + Go
  core via `gomobile`), supported emulators, setup and building the APK.
- [switch-app.md](switch-app.md): the Switch app, how it writes saves
  through the journal, and a checklist for testing on a console.
- [wiiu-plugin.md](wiiu-plugin.md): the Wii U Aroma plugin, when it
  syncs, and what still needs checking on hardware.
- [retroarch.md](retroarch.md): RetroArch WebDAV Cloud Sync (default) and
  the optional PC agent layout.
- [transfer.md](transfer.md): uploading and downloading saves in the
  panel, and the folder layouts it recognises.
- [public-api.md](public-api.md): the API for your own programs. The
  full reference is `internal/server/openapi.yaml`.

## How it works

- [architecture.md](architecture.md): the pieces, the concepts, and how
  a sync flows through them.
- [sync-rule.md](sync-rule.md): the five actions, the order they're
  checked in, and why. Read it before changing `internal/syncrule` or
  `internal/store/sync.go`.
- [protocol.md](protocol.md): the device API, the manifest's canonical
  form, error codes.
- [security.md](security.md): accounts and signing in, credentials,
  pairing, path safety, integrity, and what isn't covered yet.
- [emulators.md](emulators.md): where Eden, the yuzu family, Ryujinx and
  Cemu keep saves, with sources.
- [console-core.md](console-core.md): the C++ engine shared by the
  consoles, HTTPS, and how it's tested against the Go one.

## Working on it

- [decisions.md](decisions.md): the choices that shape the code, and
  why.
- [roadmap.md](roadmap.md): what isn't done yet.
- [plans/android-storage.md](plans/android-storage.md): reaching
  emulator saves in Android private storage (SAF and DocumentsProviders,
  custom folders, Shizuku, root).
- [design.md](design.md): the panel's words, colours, type and
  components. Read it before changing a panel screen.
- [releasing.md](releasing.md): cutting a release, the packages, and
  signing.
- [homepage.md](homepage.md): the public server's homepage and
  downloads page, and the rules for their words.

## Research

- [research/landscape.md](research/landscape.md): existing tools (RomM,
  argosy-sigil, rommsync-nx, Hoard, JKSV, SaveMii) and the gap they leave.
- [research/switch.md](research/switch.md): Switch save data, homebrew
  access, game start/stop detection, and Eden and Ryujinx layouts.
- [research/wiiu.md](research/wiiu.md): the Wii U save tree, Cemu, SaveMii,
  and Aroma plugin hooks.
- [research/sync-model.md](research/sync-model.md): versioning, conflict
  detection and safe restores.
- [research/ux.md](research/ux.md): how other tools handle setup,
  conflicts, recovery and moving saves by hand, and the principles we
  take from them.
- [research/clarity.md](research/clarity.md): keeping a dense panel
  clear: words, tables, times, status, errors and empty states.
- [research/desktop.md](research/desktop.md): tray icons, start at login,
  and signing on Linux, macOS and Windows.
- [research/hosting.md](research/hosting.md): what a hosted, multi-account
  service needs: tenancy, HTTPS on consoles, storage costs, a public API,
  legal concerns.

Claims in the research docs are marked **[source]** (read in code, with
the commit noted), **[doc]** (stated by the project or switchbrew) or
**[unverified]** (needs testing on hardware or in an emulator).
