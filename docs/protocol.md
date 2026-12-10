# Protocol, version 1

Devices talk to the server over HTTP with JSON bodies. File contents
travel separately as raw bytes, addressed by their SHA-256. The Go types
are in `internal/protocol`, and the C++ client is
`console/core/src/client.cpp`.

Every request may send `X-Crossaver-Protocol: 1`. A server that doesn't
speak that version answers `400` with code `protocol`, instead of
misreading the request. `GET /api/v1/info` reports the server's version.

Unknown JSON fields are ignored in both directions, so new optional fields
don't need a new protocol version.

## Identifiers

| Thing | Format | Example |
|---|---|---|
| Game | `<platform>:<title id>`, uppercase hex | `switch:0100F2C0115B6000`, `wiiu:00050000-101C9500` |
| Profile | chosen by the device, unique per device | `switch:EC573727F509799675F6E5112C581D7E`, `eden:EC57...`, `ryujinx:0000...0001`, `cemu:80000001` |
| Hash | SHA-256, 64 lowercase hex digits | |
| Device token | `cxd_` + 43 base64url characters | |

A Switch game is the application ID its save belongs to, which is the base
game's ID (updates and DLC have no saves of their own). A Wii U game is the
high and low words of the 64-bit title ID its save folder is named after:
`00050000` for games, `00050002` for demos.

## The manifest

A save is described by a list of entries:

```json
{"path": "account/progress.sav", "size": 4096, "sha256": "9f86d0..."}
```

Paths start with an **area**: `account/` for the player's own save, or
`device/` for the save the console keeps for every user (Switch device
saves, Wii U `user/common`). Path rules, enforced by both the server and
every client:

- valid UTF-8, at most 1024 bytes, `/` as the separator;
- no empty, `.` or `..` segments, no backslashes, no control characters;
- at most 10,000 entries per manifest, and at most 1 GiB per file.

A path that passes is safe to join onto a save folder. This is checked
again on the device before every write, not only on the server.

### Canonical form and content hash

The content hash identifies a save's content. Two devices with the same
files always compute the same hash. To compute it:

1. Sort entries by path, comparing bytes (not locale, not UTF-16).
2. Write one line per entry: `<sha256> <size> <path>\n`. Size is decimal
   with no leading zeros. There is a single space between fields and a
   newline after every line, including the last.
3. SHA-256 the result and write it as lowercase hex.

The empty manifest hashes to
`e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855`, the
hash of zero bytes. It means "no save".

Test vector, checked by both the Go and the C++ test suites:

```
aaaa...aaaa 10 account/save0.dat     (64 × "a")
bbbb...bbbb 2 device/b.bin           (64 × "b")
→ 7836286eb057c75ae6171a610a905511fe5c8efd3ed697ab268c3d32c05b2986
```

## Errors

Every error response has a JSON body:

```json
{"code": "missing_blobs", "message": "upload these blobs first", "missing": ["9f86d0..."]}
```

| Code | Status | Meaning |
|---|---|---|
| `bad_request` | 400 | Malformed input. The message says what. |
| `protocol` | 400 | The server doesn't speak this protocol version. |
| `unauthorized` | 401 | Missing, unknown or revoked token. Pair again. |
| `not_found` | 404 | No such pairing, snapshot or blob. |
| `missing_blobs` | 409 | The commit references blobs that aren't uploaded. `missing` lists them. |
| `retry` | 409 | The line changed between plan and commit in a way that needs a new plan. Call `/sync` again. |
| `too_large` | 413 | A blob or request body exceeds the limit, or the account's storage is full. |
| `rate_limited` | 429 | Too many pairings started from this network. Try again later. |
| `internal` | 500 | A server fault. Details are in the server log, not in the response. |

## Pairing

Pairing follows the shape of the OAuth device flow (RFC 8628). A console
shows a short code, and the person approves it in the web panel, so no
password is ever typed on a controller.

```
POST /api/v1/pair        {"name": "Switch", "kind": "console"}
→ 200 {"code": "K7QM-4XPR", "poll_secret": "...", "expires_in": 600, "interval": 3,
       "link_url": "http://192.168.1.20:8420/link?code=K7QM-4XPR"}

POST /api/v1/pair/poll   {"poll_secret": "..."}
→ 200 {"status": "pending"}
→ 200 {"status": "approved", "token": "cxd_...", "device_id": 4}
→ 404 not_found      (expired, or the token was already collected)
```

Anyone can start a pairing, so each network may start 20 every 15
minutes, and the server holds at most 10,000 codes waiting for approval;
past either it answers `429 rate_limited`.

Codes use 32 characters with the easily confused ones left out (no
`0/O`, `1/I/L`), and the panel accepts them in any case, with or without
the dash. Someone signed in approves the code at `/link`, and the device
joins their account.

`link_url` is that page with the code filled in, like RFC 8628's
`verification_uri_complete`: the PC agent opens it in a browser, and the
consoles show it without the query (`…/link`) next to the code. It uses
the server's configured address (`CROSSAVER_URL`), or else the address
the device used to reach it. Servers from before accounts leave it out,
and clients fall back to "approve this code in the panel". The token is created when the device first polls
after approval, and is returned exactly once. The server stores only its
SHA-256.

All other endpoints need `Authorization: Bearer cxd_...`.

## Profiles

```
PUT /api/v1/profiles     {"profiles": [{"id": "eden:EC57...", "label": "Eden · bulga"}]}
→ 200 {"profiles": [{"id": "eden:EC57...", "bound": true, "player": "bulga"}]}
```

This reports the device's local profiles, so the panel can offer them for
binding to a player. It's optional: `/sync` registers a profile it hasn't
seen. A device calls it to learn which profiles are bound, and to give the
panel readable labels.

## Sync

```
POST /api/v1/sync
{"game": "switch:0100F2C0115B6000", "title": "optional",
 "profile": "switch:EC57...", "game_version": "optional",
 "manifest": [ ...entries... ]}
```

The response's `action` is the result of the [sync rule](sync-rule.md):

| `action` | Other fields | Device does |
|---|---|---|
| `none` | `line` | nothing |
| `wait` | `line` | nothing: a conflict is open |
| `unbound` | | nothing: bind the profile in the panel |
| `push` | `line`, `missing` | upload `missing`, then `/commit` |
| `conflict` | `line`, `missing` | the same as push. The server stores it as a branch. |
| `pull` | `line`, `snapshot` with `manifest` | download, write, `/ack` |

### Commit

```
POST /api/v1/commit      (same body as /sync)
→ 200 {"action": "push", "snapshot": {"id": 31, "content_hash": "...", "created_at": 1733400000}}
→ 200 {"action": "conflict", "snapshot": {...}}
→ 200 {"action": "none"}           (the head already had these bytes)
→ 409 missing_blobs                (upload these and commit again)
→ 409 retry                        (sync again)
```

The server runs the rule again inside the commit transaction. A device
can't know in advance whether its push will land as the head or as a
conflict branch, and it doesn't need to: either way its save is stored.

### Ack

```
POST /api/v1/ack {"profile": "...", "line": 12, "snapshot": 31, "content_hash": "<hash read back from disk>"}
→ 204
```

`content_hash` must be the hash of what the device has on disk after the
restore, computed from a fresh scan, not copied from the plan. The server
records the new base only if it matches the snapshot.

### Lines

```
GET /api/v1/lines?profile=eden:EC57...
→ 200 {"lines": [{"game": "switch:0100...", "title": "...", "head": {"id": 31, "content_hash": "...", ...}}]}
```

This lists every line of the profile's player that has a head. A device
uses it to pull games it has never played itself, for example a PC agent
fetching a save first made on the Switch.

## Blobs

```
HEAD /api/v1/blobs/<sha256>    → 200 if this account has it, 404 if not
GET  /api/v1/blobs/<sha256>    → 200 application/octet-stream
PUT  /api/v1/blobs/<sha256>    → 204
```

On `PUT`, the server hashes the body as it arrives, and stores it only if
the hash matches the URL and the size is within 1 GiB. Uploading a blob
again is harmless, and the body is checked even then.

Blobs are per account. `HEAD`, `GET`, the `missing` list in a sync
answer and the check before a commit only count blobs the device's
account has uploaded. On disk, a blob is stored once however many
snapshots, lines or accounts share it. Why: [security.md](security.md#blobs-and-accounts).

Clients verify downloads too. The Go agent and the console core both
hash each file while writing it, and abort the restore if a byte is
wrong.
