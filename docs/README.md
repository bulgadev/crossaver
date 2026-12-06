# transaver docs

transaver syncs game saves between real consoles (Switch, Wii U) and the
emulators of those consoles on PCs and phones, keeping one history per
game.

Status: the server, PC agent and console core work and are tested. The
Switch app builds and is waiting for its first hardware test. The Wii U
plugin builds and is untested on hardware.

## Start here

- [architecture.md](architecture.md): the pieces, the concepts, and how a
  sync flows through them.
- [sync-rule.md](sync-rule.md): the five actions, the order they're
  checked in, and why. Read this before changing anything in
  `internal/syncrule` or `internal/store/sync.go`.
- [approach-options.md](approach-options.md): the decisions made before
  any code, and why.
- [proposal-hosted.md](proposal-hosted.md): **agreed, being built.** The
  plan for a hosted service, a web panel that works as a full client,
  desktop agents on all three OSes, and a public API.

## Reference

- [design.md](design.md): the panel's vocabulary, writing rules, colours,
  type and components. Read it before changing any panel screen.

- [protocol.md](protocol.md): the device API, the manifest's canonical
  form, error codes.
- [public-api.md](public-api.md): the API for people's own programs:
  access tokens, uploading with a base, errors. The reference is
  `internal/server/openapi.yaml`.
- [security.md](security.md): accounts and signing in (email, passkeys,
  Google, GitHub),
  credentials, pairing, path safety, integrity, and what isn't covered
  yet.

## Pieces

- [server.md](server.md): running the server, the data folder, the
  database, the panel.
- [pc-agent.md](pc-agent.md): the `transaver` command, its tray, start
  at login, its config, and what a sync pass does.
- [releasing.md](releasing.md): cutting a release, the Windows, macOS
  and Linux packages, the server image, and signing.
- [emulators.md](emulators.md): Eden and the yuzu family, Ryujinx, and
  Cemu save layouts, with sources.
- [transfer.md](transfer.md): uploading and downloading saves in the
  panel: the folder layouts it recognises and writes, and the limits.
- [console-core.md](console-core.md): the C++ engine shared by the
  consoles, and how it's tested against the Go one.
- [switch-app.md](switch-app.md): the Switch homebrew app, how it writes
  saves through the journal, and a checklist for testing on a console.
- [wiiu-plugin.md](wiiu-plugin.md): the Wii U Aroma plugin, when it
  syncs, and what still needs checking on hardware.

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
