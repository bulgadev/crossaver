package store

import (
	"context"
	"database/sql"
	"time"
)

// Prune deletes what nobody can use any more: expired pairings, sessions
// and sign-in tokens, and claims on blobs that no snapshot or RetroArch
// file uses and that are older than blobGrace (uploads whose commit never
// came, files since replaced, deleted accounts' blobs). Expired access
// tokens stay, as the panel lists them as expired.
//
// It returns every blob hash still in use, for the blob store's GC.
func (s *Store) Prune(ctx context.Context, blobGrace time.Duration) (map[string]bool, error) {
	keep := map[string]bool{}
	err := s.tx(ctx, func(tx *sql.Tx) error {
		now := s.unix()
		for _, q := range []string{
			// A pairing approved but never collected is abandoned after a day.
			"DELETE FROM pairings WHERE (approved_at IS NULL AND expires_at <= ?1) OR created_at < ?1 - 86400",
			"DELETE FROM sessions WHERE expires_at <= ?1",
			"DELETE FROM login_tokens WHERE created_at < ?1 - 86400",
		} {
			if _, err := tx.ExecContext(ctx, q, now); err != nil {
				return err
			}
		}

		used, err := usedBlobs(ctx, tx)
		if err != nil {
			return err
		}
		for h := range used {
			keep[h] = true
		}

		type claim struct {
			account int64
			hash    string
		}
		var orphans []claim
		rows, err := tx.QueryContext(ctx, "SELECT account_id, hash, created_at FROM account_blobs")
		if err != nil {
			return err
		}
		defer rows.Close()
		cutoff := now - int64(blobGrace/time.Second)
		for rows.Next() {
			var c claim
			var created int64
			if err := rows.Scan(&c.account, &c.hash, &created); err != nil {
				return err
			}
			if _, inUse := used[c.hash]; !inUse && created < cutoff {
				orphans = append(orphans, c)
			} else {
				keep[c.hash] = true
			}
		}
		if err := rows.Err(); err != nil {
			return err
		}
		rows.Close()
		for _, c := range orphans {
			if _, err := tx.ExecContext(ctx,
				"DELETE FROM account_blobs WHERE account_id = ? AND hash = ?", c.account, c.hash); err != nil {
				return err
			}
		}

		var stale []string
		rows, err = tx.QueryContext(ctx, "SELECT sha256 FROM blob_md5")
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var h string
			if err := rows.Scan(&h); err != nil {
				return err
			}
			if !keep[h] {
				stale = append(stale, h)
			}
		}
		if err := rows.Err(); err != nil {
			return err
		}
		rows.Close()
		for _, h := range stale {
			if _, err := tx.ExecContext(ctx, "DELETE FROM blob_md5 WHERE sha256 = ?", h); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return keep, nil
}
