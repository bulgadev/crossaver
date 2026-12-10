package store

import (
	"context"
	"database/sql"
	"errors"

	"github.com/bulgadev/crossaver/internal/manifest"
)

// A blob lives on disk once, but an account may only read the blobs it
// has uploaded itself (or that a snapshot of its own used before accounts
// existed). The upload has to carry the bytes even when the server already
// has them, so knowing a hash never gets anyone a file.

// ErrQuotaExceeded means an upload would take an account past its storage
// quota, or a player past the number of RetroArch files it may keep.
// Nothing was stored.
var ErrQuotaExceeded = errors.New("store: storage quota exceeded")

// ClaimBlob records that an account uploaded a blob's bytes. quota is the
// most the account may store in all, in bytes; 0 means no limit.
func (s *Store) ClaimBlob(ctx context.Context, accountID int64, hash string, size, quota int64) error {
	return s.ClaimBlobs(ctx, accountID, quota, manifest.Entry{SHA256: hash, Size: size})
}

// ClaimBlobs claims several blobs at once: all of them, or none if they
// don't fit in quota. A blob the account already has costs nothing.
func (s *Store) ClaimBlobs(ctx context.Context, accountID, quota int64, blobs ...manifest.Entry) error {
	return s.tx(ctx, func(tx *sql.Tx) error {
		now := s.unix()
		added := false
		for _, b := range blobs {
			// A fresh claim restarts the grace period Prune gives
			// claims nothing uses yet.
			res, err := tx.ExecContext(ctx, `
				UPDATE account_blobs SET size = ?, created_at = ? WHERE account_id = ? AND hash = ?`,
				b.Size, now, accountID, b.SHA256)
			if err != nil {
				return err
			}
			if n, _ := res.RowsAffected(); n > 0 {
				continue
			}
			if _, err := tx.ExecContext(ctx, `
				INSERT INTO account_blobs (account_id, hash, size, created_at) VALUES (?, ?, ?, ?)`,
				accountID, b.SHA256, b.Size, now); err != nil {
				return err
			}
			added = true
		}
		if quota <= 0 || !added {
			return nil
		}
		used, err := storageUsed(ctx, tx, accountID)
		if err != nil {
			return err
		}
		if used > quota {
			return ErrQuotaExceeded
		}
		return nil
	})
}

// StorageUsed returns the bytes of all the blobs an account has.
func (s *Store) StorageUsed(ctx context.Context, accountID int64) (int64, error) {
	return storageUsed(ctx, s.db, accountID)
}

func storageUsed(ctx context.Context, q queryer, accountID int64) (int64, error) {
	var used int64
	err := q.QueryRowContext(ctx,
		"SELECT COALESCE(SUM(size), 0) FROM account_blobs WHERE account_id = ?", accountID).Scan(&used)
	return used, err
}

// OwnsBlob reports whether an account may read a blob.
func (s *Store) OwnsBlob(ctx context.Context, accountID int64, hash string) (bool, error) {
	var one int
	err := s.db.QueryRowContext(ctx,
		"SELECT 1 FROM account_blobs WHERE account_id = ? AND hash = ?", accountID, hash).Scan(&one)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	return err == nil, err
}

// MissingBlobs returns, in order and without repeats, the hashes the
// account hasn't uploaded.
func (s *Store) MissingBlobs(ctx context.Context, accountID int64, hashes []string) ([]string, error) {
	seen := map[string]bool{}
	var out []string
	for _, h := range hashes {
		if seen[h] {
			continue
		}
		seen[h] = true
		ok, err := s.OwnsBlob(ctx, accountID, h)
		if err != nil {
			return nil, err
		}
		if !ok {
			out = append(out, h)
		}
	}
	return out, nil
}

// usedBlobs returns the size of every blob a snapshot or a RetroArch file
// uses, by hash.
func usedBlobs(ctx context.Context, tx *sql.Tx) (map[string]int64, error) {
	used := map[string]int64{}
	rows, err := tx.QueryContext(ctx, "SELECT manifest FROM snapshots")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var canonical []byte
		if err := rows.Scan(&canonical); err != nil {
			return nil, err
		}
		m, err := manifest.Parse(canonical)
		if err != nil {
			return nil, err
		}
		for _, e := range m.Entries() {
			used[e.SHA256] = e.Size
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	rows.Close()

	rows, err = tx.QueryContext(ctx, "SELECT sha256, size FROM webdav_files")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var hash string
		var size int64
		if err := rows.Scan(&hash, &size); err != nil {
			return nil, err
		}
		used[hash] = size
	}
	return used, rows.Err()
}
