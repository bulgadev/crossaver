-- Schema version 5: where each version came from.

-- "sync" (a device sent it), "choice" (kept when two saves differed),
-- "restore" (an earlier version used again) or "upload" (sent from the
-- panel). Before this, the panel worked it out from which columns were
-- empty, which can't tell an upload from a restore.
ALTER TABLE snapshots ADD COLUMN origin TEXT NOT NULL DEFAULT 'sync';
UPDATE snapshots SET origin = 'choice' WHERE profile_id IS NULL AND merge_parent_id IS NOT NULL;
UPDATE snapshots SET origin = 'restore' WHERE profile_id IS NULL AND merge_parent_id IS NULL;
