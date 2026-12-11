# PC agent

`crossaver` runs on each PC that has emulators. It finds their saves,
reports their profiles, and syncs every save whose profile is bound to a
player. The code is in `cmd/crossaver` and `internal/agent`, and the
emulator layouts are in [emulators.md](emulators.md).

## Install

Download it from the releases page: a Windows installer, a macOS `.dmg`,
or a Linux `.deb` or tarball ([releasing.md](releasing.md) has what's in
each). Or build it with `make agent`.

## Use

Started from a menu, the Start menu or Finder (no arguments, no
terminal), `crossaver` starts the tray. On Windows that's
`crossaver-tray.exe`, the GUI build of the same program; `crossaver.exe`
is for the command line.

```sh
crossaver tray                        # keep syncing, with a tray icon (the usual way)
crossaver autostart on|off            # start the tray at login
crossaver pair                        # links to crossaver.bulgaaw.com; approve the code
crossaver pair http://server:8420     # links to your own server instead
crossaver detect                      # what it found: emulators, profiles, saves
crossaver sync                        # one pass, prints each save's action
crossaver run                         # keep syncing without a tray; for servers
```

## The tray

`crossaver tray` puts an icon in the tray (the menu bar on macOS) and
syncs in the background. Its menu:

- **The status line**: "Up to date · synced 2 minutes ago", "Eden open;
  syncs when closed", "1 game needs a choice", "Can't reach the server",
  "No emulators found" or "Paused". When there's something to do in the
  panel, clicking it opens the panel.
- **Sync now**, **Pause syncing**, **Open the panel**.
- **Start at login**, a checkbox; the same as `crossaver autostart`.
- **Quit crossaver**. A pass under way finishes first.

**Not linked yet**, the tray shows "Not linked to a server", asks the
server for a code, and opens the server's `/link` page with the code
filled in, so linking is one click for someone signed in. The server is
the hosted one, `https://crossaver.bulgaaw.com`, unless the config names
another. If it can't be reached, the status line says so, and **Link
this computer…** tries again.

**Self-hosting.** While the computer isn't linked, the menu also has
**Use your own server…**. It opens a page with one field, the server's
address, served by the agent on `127.0.0.1` only (see
[security.md](security.md#the-agents-link-page)). Submitting it links to
that server the same way. Setting `"server"` in the config, or running
`crossaver pair <server>`, does the same without the page.

Once the code is approved, the tray starts syncing by itself, and turns
on Start at login: a linked computer that stops syncing after a restart
is the likeliest way this goes wrong. The menu turns it off.

**Notifications**, only for two things: a game that newly needs a choice,
and the server being unreachable for three passes in a row. Each is
announced once. They use the freedesktop notification service on Linux
and AppleScript on macOS. On Windows they aren't there yet (a toast needs
an app identity an installer registers); the status line still says
what's wrong.

The tray looks for emulators again before every pass, so one installed
after the agent started is picked up. Its log is `agent.log`, next to
the config file, and starts over (keeping `agent.log.old`) past 1 MiB.

On Linux the tray speaks the StatusNotifierItem protocol over D-Bus, so
it needs no GTK. GNOME shows such icons only with an extension
(AppIndicator); without one, the agent still syncs, and notifications
still appear. On macOS the menu-bar icon needs cgo, so it's built on a
Mac; a build made elsewhere has no tray and says so.

## Start at login

`crossaver autostart on`, or the tray's checkbox, starts `crossaver tray`
when you log in, with each system's mechanism for per-user programs:

| OS | Entry |
|---|---|
| Linux | `~/.config/autostart/crossaver.desktop` (XDG autostart) |
| macOS | `~/Library/LaunchAgents/io.github.bulgadev.crossaver.plist` |
| Windows | `crossaver` under `HKCU\Software\Microsoft\Windows\CurrentVersion\Run`, running `crossaver-tray.exe` when it's installed |

None of these is a system service: the agent has to run as you, since
emulator saves are in your home folder. A non-default `-config` is kept
in the entry. The code is in `internal/autostart`.

`pair` links to the hosted server, or to the one it's given. It opens your browser at the server's link page with the code filled
in, so approving is one click once you're signed in. On a machine without
a desktop (over SSH), it prints the link instead.

After pairing, the panel's Devices page lists the PC's profiles. Choose a
player for each one you want synced. Until you do, those saves are
reported as `unbound` and left alone.

## Config

Linking writes the config file, mode 0600, to the OS's user
config folder: `~/.config/crossaver/agent.json`,
`~/Library/Application Support/crossaver/agent.json` or
`%AppData%\crossaver\agent.json`. `-config PATH` picks another.

```json
{
  "server": "http://server:8420",
  "token": "cxd_...",
  "emulators": [
    {"type": "eden", "path": "/home/me/.local/share/eden"},
    {"type": "cemu", "path": "/games/cemu"}
  ],
  "interval_seconds": 30
}
```

Leave `emulators` out to use each emulator's default folder for the OS.
A folder that doesn't exist is skipped. Types: `eden`, `citron`,
`sudachi`, `yuzu`, `ryujinx`, `cemu`, `retroarch`.

RetroArch is **not** auto-detected by default because RetroArch's built-in
WebDAV Cloud Sync is the default solution ([retroarch.md](retroarch.md)).
Set `"retroarch": true` in `agent.json` to opt in to auto-detecting
RetroArch, or add an explicit `{"type": "retroarch", "path": "..."}` entry
under `emulators`.

## A pass

For each emulator:

1. **If it's running, skip it.** A pull could be overwritten by the
   running game, and a push could catch a save half written. Ryujinx also
   keeps its save open. The agent checks the process list (`/proc` on
   Linux, `tasklist` on Windows, `ps` on macOS) for the emulator's
   executable names, and again right before each pull writes, since
   syncing can take a while: if the emulator opened in between, the pull
   waits for the next pass.
2. Report the emulator's profiles, with labels such as `Eden · bulga`, and
   learn which are bound.
3. Sync every save on disk whose profile is bound.
4. For each bound profile, ask the server for the player's lines
   (`GET /api/v1/lines`) and pull games that exist on the server but not
   on this emulator, at the folder the emulator would use. A placeholder
   the layout finds there, such as a PS2 memory card never formatted, is
   left as it is if it's exactly the server's copy, and otherwise
   replaced by it.

A pull leaves alone any file that already matches the server's copy, so
it isn't downloaded or rewritten.

An error in one emulator is logged and doesn't stop the others.

`run` and `tray` repeat this every `interval_seconds`, and also as soon
as an emulator that was open closes: they check the process list every
3 seconds, so a save goes up within seconds of closing the game. In
practice, saves sync when you close the emulator, and the newest save is
pulled before you open it again. There's no folder watcher: saves only
change while an emulator runs, when the agent waits anyway. Re-hashing every save each pass would be wasteful, so file hashes
are cached by path, size and modification time. A hash taken within 3
seconds of the file's modification time isn't trusted on the next pass:
FAT and exFAT (SD cards, handhelds) store times in 2-second steps, so a
second write of the same size right after the first can keep both.

## Running as a service

Linux, systemd user unit (`~/.config/systemd/user/crossaver.service`):

```ini
[Unit]
Description=crossaver save sync

[Service]
ExecStart=%h/.local/bin/crossaver run
Restart=on-failure

[Install]
WantedBy=default.target
```

```sh
systemctl --user enable --now crossaver
```

That's for a machine without a desktop. On a desktop, use the tray and
Start at login instead.

## Restores

A pull writes every area of the save to `<folder>.crossaver-new`. Only
when all of them are complete and verified does it swap each one in
through `<folder>.crossaver-old`. If the agent dies halfway through a
swap, the next scan puts the old folder back. The code is in
`internal/savefs`, and `TestRecoverInterruptedSwap` covers the crash.

RetroArch, Dolphin's GameCube saves, PPSSPP and PCSX2 keep many games'
saves in one shared folder, so a save there is a set of files
(`savefs.Files`) rather than a folder:

- A pull may only write its own game's files. Every path is checked
  before anything touches disk, so a pull for one game can't overwrite
  another's.
- Every file is staged and verified first. Then each moves in, with the
  file it replaces kept as `<file>.crossaver-old`; if a rename fails, the
  ones before it are undone, so the save is all old or all new.
- If the agent dies mid-commit, the next scan puts back any old file
  whose new one is missing and clears the rest. Some files can end up new
  and some old; the next sync sees a save that matches neither side, and
  opens a conflict with both kept on the server.
- Files are written under exactly the name the server has. On a
  case-sensitive filesystem a pull won't create a file next to one whose
  name differs only in case, since Windows and macOS couldn't hold both.
