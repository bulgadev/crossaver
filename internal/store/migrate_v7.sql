-- Schema version 7: RetroArch WebDAV Cloud Sync support.
--
-- Non-save files synced by RetroArch Cloud Sync (save states, core configs,
-- thumbnails, system files) live here per player, backed by the same blob
-- store. Saves themselves live on ordinary crossaver lines (retroarch:<id>).
CREATE TABLE webdav_files (
    player_id   INTEGER NOT NULL REFERENCES players(id),
    path        TEXT    NOT NULL,
    sha256      TEXT    NOT NULL,
    md5         TEXT    NOT NULL,
    size        INTEGER NOT NULL,
    updated_at  INTEGER NOT NULL,
    PRIMARY KEY (player_id, path)
) WITHOUT ROWID;

-- Cached MD5 digests for blobs, so RetroArch's manifest.server doesn't have
-- to re-read every save blob from disk on each sync.
CREATE TABLE blob_md5 (
    sha256  TEXT PRIMARY KEY,
    md5     TEXT NOT NULL
) WITHOUT ROWID;
