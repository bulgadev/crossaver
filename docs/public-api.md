# Public API

For your own programs: list your games and their versions, download a
version, upload a save. It lives under `/api/public/v1`, next to the
device protocol (`/api/v1`, see [protocol.md](protocol.md)), which stays
for devices only.

The reference is `internal/server/openapi.yaml`, served at
`/api/public/v1/openapi.yaml`. Open it in any OpenAPI viewer, or generate
a client from it. The code is in `internal/server/public.go`.

## Tokens

Create one under **Settings → Access tokens** in the panel. Each has a
name, scopes and an expiry (30 days, 90 days, a year, or never). The
token is shown once; the server keeps only its SHA-256.

| Scope | Allows |
|---|---|
| `saves:read` | listing games and versions, downloading |
| `saves:write` | uploading |
| `devices:read` | listing devices and their profiles |

Send it as `Authorization: Bearer cxa_…`. Access tokens start with
`cxa_` and device tokens with `cxd_`, so either is easy to recognise if
it leaks. Deleting a token in Settings stops it on its next request.

## Words

The API uses the docs' words, not the panel's: a **game** is one game for
one player (a line), and a **snapshot** is one version of its save. The
game's `current_snapshot` is the save devices get.

## Example

```sh
TOKEN=cxa_...
API=https://saves.example.com/api/public/v1

# Games, with their current version and download formats.
curl -s -H "Authorization: Bearer $TOKEN" $API/games

# The current version of game 1, for JKSV.
curl -s -H "Authorization: Bearer $TOKEN" -OJ "$API/snapshots/14/download?format=jksv"

# Upload a save made from version 14.
curl -s -H "Authorization: Bearer $TOKEN" -H "Content-Type: application/zip" \
  --data-binary @save.zip "$API/games/1/upload?base=14"
```

## Uploading

`POST /games/{id}/upload?base=<version>` takes a zip as the request body.
The zip can be in any layout the panel's upload recognises
([transfer.md](transfer.md)): an Eden, Cemu or Ryujinx folder, a JKSV or
Checkpoint backup, a zip crossaver gave out, or a plain save folder.

`base` is the version the save was made from, and it's required. If it's
still the current version, the upload becomes the current one, with
origin `api`, and devices get it on their next sync. If it isn't, the
answer is `409 not_current` with the current version's id in `current`,
and nothing is stored. The program can download that version and decide
what to do, then upload again with the new base. The check runs before
the body is read, and again when the version is stored, so two programs
racing can't both win.

A device that changes the save behaves differently: it goes through the
sync rule, and a real conflict waits for someone to choose in the panel
([sync-rule.md](sync-rule.md)). An API caller is a program that can
handle a refusal, the way `git push` refuses a push that isn't a fast
forward. A choice would need someone to come to the panel, and only then
would the program learn what happened.

## Errors

Every error is JSON, `{"code": "…", "message": "…"}`:

| Status | Code | Meaning |
|---|---|---|
| 400 | `bad_request` | `base` missing, or a download format the game doesn't have |
| 401 | `unauthorized` | no token, or one that's unknown, deleted or expired |
| 403 | `insufficient_scope` | the token lacks the scope in `scope` |
| 404 | `not_found` | no such game, version or device on this account |
| 409 | `not_current` | the upload's base isn't the current version |
| 413 | | the upload is over 2 GiB |
| 413 | `too_large` | the account's storage is full |
| 422 | `bad_upload` | not a zip, another game's save, several saves, or empty |
| 500 | `internal` | the server's log has the details |

Another account's ids answer `404`, the same as ids that don't exist.

## Browsers

The API sends `Access-Control-Allow-Origin: *`, so web apps on other
sites can call it. That's safe because it reads no cookies: a request
carries its own token or nothing, so a page can't borrow someone's
session.

## Not done yet

- Rate limits. A public server should sit behind a proxy that limits
  request rates (see [security.md](security.md#not-covered-yet)).
- Webhooks (`snapshot.created`, `conflict.opened`) and OAuth apps.
- Choosing in the panel, restoring and pinning through the API.
