# The sync model: why "upload the newest file" loses saves

This is the part of the project with the most risk and the most room to
do better than the existing tools.

## A save is an opaque tree

To us a save is a set of files with no meaning attached. We can't merge
two of them. If the phone and the Switch both moved on from the same
starting point, one of the two runs has to be picked, and the other kept
somewhere the user can get it back.

## Timestamps are the wrong tool

Most hobby sync tools pick by modification time. That breaks in ways
that are normal for this setup:

- The Switch clock can be changed by the user, and is wrong after some
  homebrew setups.
- Restoring a backup or copying a folder resets mtimes.
- A device that played offline for a week uploads "newer" files that are
  built on an old base.
- Syncthing turns these cases into `*.sync-conflict-*` files next to the
  save, which the game ignores. Eden's own Syncthing guide warns that
  this can lose progress.

## Lineage instead of clocks

Each snapshot records the snapshot it was based on (its parent). Every
device remembers the last snapshot it pulled or pushed for each game
(its base). Then a push is one of three things:

| Device base vs. server head | Meaning | Action |
|---|---|---|
| base == head | normal progress | fast-forward, the new snapshot becomes head |
| base is an ancestor of head, local unchanged since base | device is behind | pull head |
| base is an ancestor of head, local changed | two devices played from the same point | **conflict**: keep both, head stays put, the user picks |

This is git's model with the merge step removed. RomM's server reached
the same design: a stale push is kept as a branch and answered `409 moved`
(`docs/BACKEND_ARCHITECTURE.md` §7.6a in rommapp/romm). That two projects
arrived at it independently is a good sign.

"Local changed" needs a definition that ignores noise. Two cases matter:

- **Content hash over a canonical form.** Sort the members by path and
  hash path, size and content. Leave out files the game rewrites without
  progress (RomM leaves out clock members). For Switch and Wii U this
  list is per game and starts out empty.
- **Unchanged after a launch.** Opening a game and quitting often
  rewrites the save with identical bytes, or bytes that differ only in a
  timestamp. If the canonical hash matches, it isn't a change.

## Storage

Snapshots are file trees, and most of a save is unchanged between
sessions. Store files by content (SHA-256) and snapshots as manifests,
like Hoard and git do. Then:

- Keeping every version costs only the bytes that changed.
- An upload sends the manifest first, and the server asks only for the
  blobs it lacks.
- Integrity can be checked: the restore path re-hashes before it writes
  anything to a console.

## Writing to a console safely

The order of a restore on a device:

1. Take a local snapshot of what is there now and upload it, or keep it
   on SD if offline. Never overwrite something the server hasn't seen.
2. Write the new files to a temp location (on Switch, inside the save
   filesystem, then commit; on Wii U, a sibling folder, then rename).
3. Verify the hashes.
4. Commit. On Switch, `fsFsCommit` on the save filesystem is atomic:
   it's all or nothing. The Wii U has no atomic multi-file commit, so a
   power cut mid-write needs a recovery path on next boot. **[unverified]**
   whether a rename inside the save folder is atomic on the Wii U's FS.

## Things the model needs that people forget

- **Logical player mapping.** UIDs differ per device ([switch.md](switch.md#profiles-never-line-up)).
- **Game version** on every snapshot, with a warning when moving a save to
  an older game version.
- **Retention.** Keep everything by default (saves are small), then let
  the user prune. Pin snapshots ("before the final boss").
- **Device identity.** Each device gets its own token so one device can
  be revoked, and so the UI can say "Switch, 2h ago" instead of showing
  hashes.
