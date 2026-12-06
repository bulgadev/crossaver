# Uploading a save in the panel

A game's page has **Upload a save**. The uploaded save becomes the
game's current save, and devices get it on their next sync. It's for
moving a save in by hand: from a JKSV or Checkpoint backup, from an
emulator on a machine without the agent, or from a zip the panel gave
you earlier.

The code is in `internal/upload` (working out what an upload is) and
`internal/server/upload.go` (receiving it).

## What happens

1. The browser sends either one zip or the files of a folder. A folder's
   files arrive with their paths inside it as their names; the server
   reads those from the raw multipart headers, since Go's `FileName`
   keeps only the last element.
2. The server stores every file as a blob, hashing it on the way in
   (`blobstore.Add`), and unpacks a zip the same way.
3. `upload.Detect` works out which files are the save and maps them onto
   the two areas of a snapshot (see
   [protocol.md](protocol.md#the-manifest)).
4. `store.Upload` adds a snapshot on top of the current one, with origin
   `upload`, and makes it current. An upload identical to the current
   save changes nothing. The game page shows an undo bar; Undo is a
   restore of the previous version.

A panel upload doesn't go through the sync rule. The person is looking
at the game's current save when they choose to replace it, which makes
it the same kind of decision as "Use this version". The public API's
upload will be different: a script can't see the page, so it will send
the version it started from and get a conflict if that isn't current
(see [proposal-hosted.md](proposal-hosted.md#public-api)).

An open conflict stays open after an upload. "Keep the current save"
then keeps the upload.

## Layouts

`Detect` tries these in order and uses the first that fits. Each layout
follows [emulators.md](emulators.md); this only reads paths.

| Layout | Recognised by | Mapping |
|---|---|---|
| Eden, yuzu | `…/save/0000000000000000/<user>/<title>/` or `…/account/<user>/<title>/0/` and `…/device/<title>/0/` | user folders to `account/`, the zero user and `device/` to `device/` |
| transaver | `account/` and `device/` at the top, under any wrapping folders | as is |
| Cemu | `…/<low>/user/<persistent id>/` and `…/user/common/` | the user to `account/`, `common` to `device/`; `meta/` is left out |
| Ryujinx | a save id folder, or its contents, with `0/` and `1/` holding the same file names | `0/` (the committed copy) to `account/`; `1/` is left out |
| A save folder | anything else: JKSV, Checkpoint, SaveMii, files picked by hand | everything to `account/` |

Eden goes before transaver because Eden's newer folders are also called
`account/` and `device/`; its paths are the more specific.

**Wrapping folders.** Zips and folder uploads usually add a folder or
two around the save (`Link - 2026-12-01 @ 18.42.10/`). For a plain save
folder, the server drops shared leading folders until the paths match
the current save's files best. With no current save, or nothing in
common, it drops every shared folder. That keeps a save whose only
content is one folder (`slot1/…`) intact when the current save has it
the same way.

**Refused**, with a message saying what to do:

- an Eden, Cemu or Ryujinx folder for another game (a Switch title id
  matches if all but its last byte agree, as Eden's newer folders clear
  it), or a zip the panel downloaded for another game (going by its
  name, `switch-<title id>-…`). When the account has that game, the
  message names it;
- more than one save: two users, two games, two Ryujinx save ids;
- a folder of several dated JKSV or Checkpoint backups;
- nothing but `.DS_Store`, `__MACOSX/` and other operating-system files,
  which are always dropped.

## Limits

The whole request, or a zip once unpacked, can be at most 2 GiB, with at
most 10,000 files and 1 GiB per file. A zip's own size fields aren't
trusted: the limits apply to the bytes actually read. A zip waits in the
blob store's `tmp/` folder while it's unpacked.

## Not done yet

- Uploading a save for a game that has no versions yet. Only games a
  device has synced have a page.
- Hashing in the browser, so unchanged files aren't sent again. Saves are
  small enough that this can wait.
- Blobs from an upload that was refused stay on disk, as nothing prunes
  blobs yet.
