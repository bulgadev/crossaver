# Switch app

`console/switch` is a homebrew app (`crossaver.nro`) that syncs the
Switch's own saves with the server. It runs the shared
[console core](console-core.md). Everything Switch-specific is in four
files:

| File | What it does |
| --- | --- |
| `nx_save.*` | Lists users and saves, reads game names, and implements `SaveStore` over a mounted save filesystem. |
| `main.cpp` | Screens: setup and pairing, then the main screen with users and results. |
| `config.*`, `file_log.*` | Settings and a log on the SD card. |
| `ui.*` | The text console: layout, colours, the system keyboard. |

## Building

```sh
docker run --rm -v "$PWD":/src -w /src/console/switch devkitpro/devkita64 make
```

That produces `console/switch/crossaver.nro`. Copy it to `/switch/` on the
SD card.

## Using it

Start it from the Homebrew Menu. Launching through a game (hold R while
starting any game) gives it full memory, and guarantees no game is
running. Launching from the Album also works, as long as no game is
suspended in the background.

1. **First run.** Press A to link to the hosted server,
   `https://crossaver.bulgaaw.com`. To self-host, press Y instead and type
   your server's address, for example `http://192.168.1.20:8420` on the
   home network. The app shows a code and the address to type it at
   (`<server>/link`). Open that on a phone or computer, sign in, and type
   the code. The app continues by itself.
2. **Bind users.** In the panel's Devices page, the Switch's users appear
   as `Switch · <nickname>`. Choose a player for each one you want
   synced. Back on the Switch, Y refreshes the list.
3. **Sync.** Press A. Every save of every bound user is synced, and the
   results are listed with problems first.

| Status | Meaning |
|---|---|
| `pushed` | This Switch had newer progress. It's on the server now. |
| `pulled` | The server had newer progress. It's on this Switch now. |
| `in sync` | Nothing to do. |
| `conflict` | Both sides changed. Both are kept; pick one in the panel. |
| `waiting` | A conflict is still open in the panel. The save is left alone. |
| `no save` | The player has this game on the server, and it's installed here, but this Switch has no save for it yet. See [Bringing a save to a new console](#bringing-a-save-to-a-new-console). |
| `error` | Details are in the row and in `sdmc:/config/crossaver/switch.log`. |

Settings are in `sdmc:/config/crossaver/switch.json`. X forgets the
server, keeping the address for next time.

## How a save is read and written

Saves are opened with `fsOpenSaveDataFileSystem`, using the game's
application id, the user, and the save type (account or device). The
saves are mounted as `cxsa:/` and `cxsd:/` through fsdev, so the core's
ordinary POSIX file code reads and writes them.

A save is a journaled filesystem, and that's what makes a restore safe:

1. `begin_replace` deletes the current files *inside the journal*. The
   game would still see the old save.
2. Each file is written and verified against its hash.
3. `commit_replace` calls `fsdevCommitDevice`. Only now does the new save
   replace the old one, in a single step.

If anything fails before step 3, the store unmounts without committing,
and the save stays exactly as it was.

A game that's running holds its save open. The app can't mount it, so it
reports an error for that save and changes nothing. Close the game and
sync again.

## Bringing a save to a new console

The app only writes into saves that already exist. It doesn't create save
data, because the size and journal of a new save come from the game's
control data, and getting them wrong could leave a save the game can't
open. So, for a game you've played elsewhere but never on this Switch:

1. Start the game once, so the system creates its save, and quit.
2. Sync. The fresh save and the server's save disagree and this console
   has no history on the line, so the server reports a `conflict`
   instead of guessing.
3. In the panel, keep the server's side. The next sync pulls it.

Creating the save data directly, the way JKSV does, would remove steps 1
to 3. It's planned once the sync itself has been tested on hardware.

## Identifiers

- Game: `switch:` + the application id in uppercase hex.
- Profile: `switch:` + the user id, high 64 bits first, in uppercase.
  That's the spelling Eden and the other yuzu forks use for save folders,
  so a user whose NAND was dumped into Eden shows the same id there.

## HTTPS

`https://` addresses work, through mbedTLS in the core
([console-core.md](console-core.md#https)). The server's certificate has
to be from an authority in Mozilla's set (Let's Encrypt and the other
public ones), for the name typed, not an IP address. The Switch's clock
has to be about right, or every certificate looks expired or not yet
valid; the error says so.

For a server with its own authority (Caddy's internal one, or a
homelab CA), put that authority's certificate, in PEM, at
`sdmc:/config/crossaver/ca.pem`. It's trusted alongside the built-in
set.

## Not verified on hardware yet

These follow switchbrew and libnx, but haven't been tried on a console:

- Closing a save filesystem without committing drops the uncommitted
  changes. Abort depends on this.
- **Journal size.** Each save has a fixed journal. A restore that writes
  more than the journal holds fails partway, and should leave the old
  save untouched (see above). The app then says so. If a real game hits
  this, the fix is to commit in pieces, giving up atomicity for that
  game only.
- HTTPS: that csrng gives mbedTLS its randomness, and how long a
  handshake takes on the console.
- A game with only a device save is synced under every bound user. If two
  bound players play such a game, its save moves between their lines.

## Testing on a console

Before the first real sync, **back up your saves with JKSV.** Then, with a
game you don't mind risking:

1. Pair, bind your user, sync. The game should show `pushed`, and its
   files should appear in the panel. Download the snapshot from the panel
   and compare it with a JKSV backup.
2. Play a little, sync again: `pushed`. Check that the panel's history
   shows two snapshots.
3. In the panel, restore the first snapshot. Sync: `pulled`. Start the
   game and check that the progress went back.
4. Start the game, press HOME (leaving it suspended), open the app from
   the Album and sync. That save should show an error, and nothing should
   change.
5. With Eden on a PC running the agent, play on one and sync both sides,
   then the other way around.
6. Make a conflict: play on both without syncing in between, then sync
   both. One side shows `conflict`. Resolve it in the panel, sync both
   again, and both should hold the side you picked.
7. Pair again with the server behind HTTPS (Caddy in front of it, with a
   real name), and sync. Then set the Switch's clock a year ahead and
   check that the error names the clock.

Report anything odd with the log file, `sdmc:/config/crossaver/switch.log`.
