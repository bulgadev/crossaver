# transaver docs

transaver syncs game saves between real consoles (Switch, Wii U) and the
emulators of those consoles on PCs and phones, keeping one history per
game.

Status: research. No code yet.

## Start here

- [approach-options.md](approach-options.md): decisions. Decision 1 is
  settled (own server, interop at the edges, our own code); the rest are
  proposals.
- [architecture.md](architecture.md): the proposed design. Pieces,
  concepts, the sync decision rule, protocol, and repo layout.

## Research

- [research/landscape.md](research/landscape.md): existing tools (RomM,
  argosy-sigil, rommsync-nx, Hoard, JKSV, SaveMii) and the gap they leave.
- [research/switch.md](research/switch.md): Switch save data, homebrew
  access, game start/stop detection, and Eden and Ryujinx layouts.
- [research/wiiu.md](research/wiiu.md): the Wii U save tree, Cemu, SaveMii,
  and Aroma plugin hooks.
- [research/sync-model.md](research/sync-model.md): versioning, conflict
  detection and safe restores.

Claims in the research docs are marked **[source]** (read in code, with
the commit noted), **[doc]** (stated by the project or switchbrew) or
**[unverified]** (needs testing on hardware or in an emulator).
