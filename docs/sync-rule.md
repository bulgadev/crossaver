# The sync rule

Every sync, on every device, comes down to one function:
`syncrule.Decide` in `internal/syncrule`. It takes four facts and returns
one of five actions. This page explains those rules and why they are in
that order. The background research is in
[research/sync-model.md](research/sync-model.md).

## Words

- **Line**: one save history, for one player and one game. Each player
  has their own line for Breath of the Wild, on whichever device they
  play it.
- **Snapshot**: one stored version of the save. It is a manifest of files,
  so its identity for syncing is the manifest's **content hash** (see
  [protocol.md](protocol.md#the-manifest)). Snapshots form a graph: each
  has a parent and may have a second, merge parent.
- **Head**: the line's current snapshot.
- **Base**: for each profile on each device, the snapshot it last synced.
  It is kept on the server, so a device can reinstall without losing it.
- **Local**: the content hash of what is on the device right now. A device
  with no save for the game sends the hash of the empty manifest.

## The input

```go
type Input struct {
    Local      string     // content hash on the device now
    Base       *Snapshot  // what this profile last synced, or nil
    Head       *Snapshot  // the line's head, or nil for a new line
    InConflict bool       // this profile's base is the branch of an open conflict
}
```

## The rules

They are checked in order. The first match wins.

| # | When | Action | Why |
|---|---|---|---|
| 1a | no head, no local save | `none` | Nothing exists anywhere yet. |
| 1b | no head | `push` | The first device with a save defines the line. |
| 2 | local = head | `none` | Already identical, however it got there: the same save made on two devices, a manual copy, a restore. |
| 3a | in conflict, and local is empty or still the branch | `wait` | The user has to pick a side in the panel. Until then, leave the save alone. |
| 3b | in conflict, local changed | `conflict` | The user kept playing on the losing side. The new progress becomes the tip of the same conflict, so there's still one decision to make, not two. |
| 4 | no local save | `pull` | Nothing to lose. |
| 5 | no base | `conflict` | A device joins a line with its own progress. We can't tell whether it's ahead or behind, so a person decides. |
| 6 | local = base | `pull` | Unchanged since the last sync, and the line moved on. |
| 7a | base = head | `push` | Changed since the last sync, and nobody else moved the head: fast-forward. |
| 7b | otherwise | `conflict` | Changed since the last sync, and so did the line. |

The server adds a sixth answer, `unbound`, before the rule runs. It means
the device's profile isn't linked to a player yet, so the server doesn't
know whose line this is. Nothing is stored or sent.

## What each action does

**`none`.** If the device holds the head through some other route, its
base moves to the head (rule 2). An open conflict that has become
pointless because both sides now hold the same bytes is closed as
`converged`.

**`push`.** Two phases, so a slow upload never holds a lock:

1. `/sync` returns `push` and the list of blobs the server doesn't have.
2. The device uploads them.
3. `/commit` sends the same manifest again. The server checks that every
   blob is there and **runs the rule again inside the write
   transaction**. If another device pushed in the meantime, rule 7a no
   longer matches, 7b does, and the push is stored as a conflict branch
   instead of overwriting the head. This makes racing devices safe without
   any locking across requests.

**`pull`.** The plan carries the head's manifest. The device downloads,
verifies and writes the files, then reads its save back and acks the hash
of what is actually on disk. The server moves the base only if that hash
equals the snapshot's. A half-written restore is never counted as synced:
the next sync sees a local that matches neither base nor head, and the
user gets a conflict rather than a silent loss.

**`conflict`.** The device's save is stored as a snapshot whose parent is
the device's base (where it branched off), and a conflict is opened for
the line and profile. The head stays where it is. The device's base
becomes the branch, so it is "in conflict" from then on (rule 3).

**`wait`.** Nothing happens. The device leaves its save alone.

## Resolving a conflict

The panel shows the head and the branch side by side. Picking one creates
a **new** snapshot with:

- the chosen side's files,
- parent = the current head,
- merge parent = the branch.

It becomes the head. Nothing is deleted, and the side that lost stays in
history, one click from being restored.

Making a new snapshot, rather than pointing the head back at the branch,
is what lets every device move on without special cases. The device on
the head side has base = old head. That's no longer the head, and its
local equals its base, so rule 6 pulls. The device on the branch side has
its conflict closed, so rule 3 stops applying. Its local equals its base,
so rule 6 pulls for it too. If the winner's bytes are already on a device,
rule 2 answers `none`.

Restoring an old snapshot from the panel works the same way: a new head
with the old content, parent = the current head.

## What the rule guarantees

`internal/syncrule/syncrule_test.go` checks the table above row by row.
It also runs a randomized model: 300 seeds, each with two to four
devices making random plays, syncs and conflict resolutions. It checks
two things:

- **No progress is lost.** Every save a device ever made is either the
  head, an ancestor of the head, or the branch of an open conflict. In
  every case it's still stored.
- **Devices converge.** Once play stops and the open conflicts are
  resolved, a few rounds of syncing leave every device holding the head.

The race between plan and commit is tested against the real store:
`TestRacingPushesBecomeAConflict` in `internal/store` has two devices plan
a push from the same base, and checks that the second commit lands as a
conflict branch with both saves kept.

## What it doesn't do

- **No merging inside a save.** Save files are opaque binary formats. When
  two devices both made progress, a person picks one; the server never
  combines them.
- **No clocks.** "Newer" is never decided by timestamps. Device clocks are
  wrong often enough, especially on consoles with a dead RTC battery or a
  homebrew time sync. The panel shows times to help the person choose,
  and that's all they're used for.
