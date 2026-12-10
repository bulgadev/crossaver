# RetroArch

crossaver supports RetroArch in two ways, both backed by the same save
history and game lines:

1. **WebDAV Cloud Sync (default).** RetroArch has a WebDAV Cloud Sync client
   built in, so it works on phones, tablets, handhelds, Steam Deck, Switch
   homebrew RetroArch, and desktops without installing a separate app.
2. **PC agent (optional).** On a PC, you can opt the crossaver agent into
   syncing RetroArch's saves folder directly for native 3-way conflict
   detection instead of using WebDAV.

Both map saves onto the exact same `retroarch:<id>` game lines and manifest
paths, so a save pushed over WebDAV from a phone can be pulled by the PC
agent on a desktop (and vice versa).

## Default: WebDAV Cloud Sync

1. Open **Devices → Connect RetroArch** in the crossaver panel, give the
   device a name (for example, `Steam Deck RetroArch`), and create its
   WebDAV credentials.
2. In RetroArch, open **Settings → Saving → Cloud Sync**:
   - **Cloud Sync:** On
   - **Cloud Sync Driver:** `webdav`
   - **WebDAV URL:** `https://<your-server>/webdav/retroarch/` (keep the
     trailing slash)
   - **WebDAV Username:** `crossaver`
   - **WebDAV Password:** the `cxd_...` token shown once in the panel
3. In RetroArch, open **Settings → Saving** and make sure **Write Saves to
   Content Directory** (`savefiles_in_content_dir`) is **off**, so saves
   live under RetroArch's saves folder where Cloud Sync tracks them.

If you use the same sorting settings across devices (for example
`sort_savefiles_enable` on everywhere, or off everywhere), their save paths
match automatically.

### How the WebDAV endpoint works

Source: RetroArch `network/cloud_sync/webdav.c` and `tasks/task_cloudsync.c`.

- Endpoint: `/webdav/retroarch/` with HTTP Basic Auth (`cxd_...` device
  token as password; revoking or unbinding the device in the panel stops
  syncing immediately). Only a token from **Connect RetroArch** works;
  another device's token gets `403 Forbidden`.
- `OPTIONS` advertises `DAV: 1` and WebDAV methods (`MKCOL`, `COPY`, `MOVE`,
  `PROPFIND`, `GET`, `HEAD`, `PUT`, `DELETE`).
- `GET /webdav/retroarch/manifest.server` is synthesized dynamically from
  the player's current `retroarch:` save snapshots plus any non-save Cloud
  Sync files (`states/`, `config/`, `thumbnails/`, `system/`), sorted
  case-insensitively with lowercase MD5 digests. Restoring an older version
  in the crossaver panel or pushing from the PC agent immediately updates
  `manifest.server`, so RetroArch downloads the change on its next sync.
- `PUT /webdav/retroarch/saves/<relpath>` stores the file as a crossaver
  snapshot on its `retroarch:<id>` line (grouping companion files like
  `.srm` + `.rtc` onto one game line). Every version stays in history.
- Uploads follow the [sync rule](sync-rule.md) like any device's.
  RetroArch doesn't say which version it edited, so crossaver uses the
  last one this device uploaded or downloaded (a `GET` of a save counts).
  Built on the current save, an upload becomes the new current save.
  Built on an older one, because another device saved in between and
  RetroArch hadn't downloaded it yet, it's kept as this device's side of
  a conflict and the current save stays, until you choose on the panel
  or the device downloads the current save. An upload of the file the
  current save already has, or of the one this device last had, stores
  nothing.
- Paths match case-insensitively, as RetroArch compares them: a save's
  file replaces the same name in any case, and a non-save file is looked
  up by exact name first, then in any case.
- A full account gets `507 Insufficient Storage` (see
  [security.md](security.md#storage)), and each player may keep 10,000
  non-save files.
- `COPY` backups to `deleted/` (sent by RetroArch when destructive sync is
  off) return `201 Created` when the file exists and `404 Not Found` on a
  first upload; crossaver's immutable snapshots already preserve every old
  version.
- Non-save files (`states/`, `config/`, etc.) are stored per player in
  `webdav_files` backed by the same blob store so RetroArch's 3-way
  manifest diff works cleanly with any Cloud Sync toggles enabled.

## Optional: PC agent

RetroArch is **off by default** in the PC agent so it won't fight with
RetroArch's built-in WebDAV Cloud Sync. To use the PC agent instead on a
computer (turn WebDAV Cloud Sync off on that machine if you do):

- Auto-detect RetroArch's default folder by setting `"retroarch": true` in
  `agent.json`:

  ```json
  {
    "server": "https://crossaver.bulgaaw.com",
    "token": "cxd_...",
    "retroarch": true
  }
  ```

- Or point at a specific RetroArch config or saves folder in `"emulators"`:

  ```json
  {
    "server": "https://crossaver.bulgaaw.com",
    "token": "cxd_...",
    "emulators": [
      {"type": "retroarch", "path": "/home/me/.config/retroarch"}
    ]
  }
  ```

Then bind the `RetroArch · Saves` profile to a player on the panel's
**Devices** page.

RetroArch keeps every game's saves in one folder, so a pull writes only
its own game's files, staged and swapped in all or nothing (see
[pc-agent.md](pc-agent.md#restores)).

## Game identity and layout

Source: `internal/retroarch/retroarch.go`.

- RetroArch names saves by ROM filename under `saves/` (optionally inside
  core or content subfolders, e.g. `mGBA/Pokemon Emerald.srm`).
- Stripping the file extension produces the relative stem (e.g.
  `mGBA/Pokemon Emerald`), so companion files like `.srm` and `.rtc` share
  one game line.
- The game ID is `retroarch:<32 uppercase hex>` — the first 16 bytes of
  `SHA-256(lowercase(relStem))`, so case differences across Windows, macOS,
  Linux, Android, and iOS map to the same game.
- Each save file is stored in the manifest at `account/<relpath>`.
