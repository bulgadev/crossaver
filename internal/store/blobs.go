package store

import (
	"context"
	"database/sql"
	"errors"
)

// A blob lives on disk once, but an account may only read the blobs it
// has uploaded itself (or that a snapshot of its own used before accounts
// existed). The upload has to carry the bytes even when the server already
// has them, so knowing a hash never gets anyone a file.

// ClaimBlob records that an account uploaded a blob's bytes.
func (s *Store) ClaimBlob(ctx context.Context, accountID int64, hash string) error {
	_, err := s.db.ExecContext(ctx,
		"INSERT OR IGNORE INTO account_blobs (account_id, hash) VALUES (?, ?)", accountID, hash)
	return err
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
