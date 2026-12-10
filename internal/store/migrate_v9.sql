-- Schema version 9: storage use.
--
-- Each claim records the blob's size, so an account's storage is a sum
-- over its claims, and when it was made, so a claim no snapshot or
-- RetroArch file uses yet is kept for a while (an upload waiting for its
-- commit) before Store.Prune drops it. Sizes of existing claims are
-- filled in from manifests and RetroArch files by Store.migrate.
ALTER TABLE account_blobs ADD COLUMN size INTEGER NOT NULL DEFAULT 0;
ALTER TABLE account_blobs ADD COLUMN created_at INTEGER NOT NULL DEFAULT 0;
UPDATE account_blobs SET created_at = CAST(strftime('%s', 'now') AS INTEGER);
