# PC agent

`transaver` runs on each PC that has emulators. It finds their saves,
reports their profiles, and syncs every save whose profile is bound to a
player. The code is in `cmd/transaver` and `internal/agent`, and the
emulator layouts are in [emulators.md](emulators.md).

## Use

```sh
transaver pair http://server:8420     # opens the panel's /link page; approve the code
transaver detect                      # what it found: emulators, profiles, saves
transaver sync                        # one pass, prints each save's action
transaver run                         # keep syncing; run this as a service
```

`pair` opens your browser at the server's link page with the code filled
in, so approving is one click once you're signed in. On a machine without
a desktop (over SSH), it prints the link instead.

After pairing, the panel's Devices page lists the PC's profiles. Choose a
player for each one you want synced. Until you do, those saves are
reported as `unbound` and left alone.

## Config

`transaver pair` writes the config file, mode 0600, to the OS's user
config folder: `~/.config/transaver/agent.json`,
`~/Library/Application Support/transaver/agent.json` or
`%AppData%\transaver\agent.json`. `-config PATH` picks another.

```json
{
  "server": "http://server:8420",
  "token": "tsv_...",
  "emulators": [
    {"type": "eden", "path": "/home/me/.local/share/eden"},
    {"type": "cemu", "path": "/games/cemu"}
  ],
  "interval_seconds": 30
}
```

Leave `emulators` out to use each emulator's default folder for the OS.
A folder that doesn't exist is skipped. Types: `eden`, `citron`,
`sudachi`, `yuzu`, `ryujinx`, `cemu`.

## A pass

For each emulator:

1. **If it's running, skip it.** A pull could be overwritten by the
   running game, and a push could catch a save half written. Ryujinx also
   keeps its save open. The agent checks the process list (`/proc` on
   Linux, `tasklist` on Windows, `ps` on macOS) for the emulator's
   executable names.
2. Report the emulator's profiles, with labels such as `Eden · bulga`, and
   learn which are bound.
3. Sync every save on disk whose profile is bound.
4. For each bound profile, ask the server for the player's lines
   (`GET /api/v1/lines`) and pull games that exist on the server but not
   on this emulator, at the folder the emulator would use.

An error in one emulator is logged and doesn't stop the others.

`run` repeats this every `interval_seconds`. In practice, saves sync when
you close the emulator, and the newest save is pulled before you open it
again. Re-hashing every save each pass would be wasteful, so file hashes
are cached by path, size and modification time.

## Running as a service

Linux, systemd user unit (`~/.config/systemd/user/transaver.service`):

```ini
[Unit]
Description=transaver save sync

[Service]
ExecStart=%h/.local/bin/transaver run
Restart=on-failure

[Install]
WantedBy=default.target
```

```sh
systemctl --user enable --now transaver
```

On Windows and macOS, start `transaver run` at login (Task Scheduler, or
a launchd agent). Native service wrappers are on the list.

## Restores

A pull writes every area of the save to `<folder>.transaver-new`. Only
when all of them are complete and verified does it swap each one in
through `<folder>.transaver-old`. If the agent dies halfway through a
swap, the next scan puts the old folder back. The code is in
`internal/savefs`, and `TestRecoverInterruptedSwap` covers the crash.
