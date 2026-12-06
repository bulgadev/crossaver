package store

import (
	"context"
	"crypto/rand"
	"database/sql"
	"errors"
	"time"
)

// Passkey is a WebAuthn credential that signs an account in. The store
// keeps the credential as the bytes the caller hands it; checking
// signatures is the server's job (see internal/server/passkeys.go).
type Passkey struct {
	ID         []byte
	AccountID  int64
	Name       string
	Credential []byte
	CreatedAt  time.Time
	LastUsedAt *time.Time
}

// ErrPasskeyExists means a passkey with that credential id is already
// registered, to this account or another.
var ErrPasskeyExists = errors.New("store: that passkey is already registered")

// UserHandle returns the account's WebAuthn user handle, creating it the
// first time.
func (s *Store) UserHandle(ctx context.Context, accountID int64) ([]byte, error) {
	var handle []byte
	err := s.tx(ctx, func(tx *sql.Tx) error {
		err := tx.QueryRowContext(ctx, "SELECT user_handle FROM accounts WHERE id = ?", accountID).Scan(&handle)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil || handle != nil {
			return err
		}
		handle = make([]byte, 32)
		rand.Read(handle)
		_, err = tx.ExecContext(ctx, "UPDATE accounts SET user_handle = ? WHERE id = ?", handle, accountID)
		return err
	})
	return handle, err
}

const passkeyColumns = "id, account_id, name, credential, created_at, last_used_at"

func scanPasskey(r scanner) (Passkey, error) {
	var k Passkey
	var created int64
	var used sql.NullInt64
	err := r.Scan(&k.ID, &k.AccountID, &k.Name, &k.Credential, &created, &used)
	if errors.Is(err, sql.ErrNoRows) {
		return Passkey{}, ErrNotFound
	}
	k.CreatedAt = time.Unix(created, 0)
	if used.Valid {
		t := time.Unix(used.Int64, 0)
		k.LastUsedAt = &t
	}
	return k, err
}

// Passkeys lists an account's passkeys, oldest first.
func (s *Store) Passkeys(ctx context.Context, accountID int64) ([]Passkey, error) {
	rows, err := s.db.QueryContext(ctx,
		"SELECT "+passkeyColumns+" FROM passkeys WHERE account_id = ? ORDER BY created_at, rowid", accountID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Passkey
	for rows.Next() {
		k, err := scanPasskey(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, k)
	}
	return out, rows.Err()
}

// AddPasskey registers a passkey for an account.
func (s *Store) AddPasskey(ctx context.Context, accountID int64, id []byte, name string, credential []byte) error {
	res, err := s.db.ExecContext(ctx, `
		INSERT INTO passkeys (id, account_id, name, credential, created_at) VALUES (?, ?, ?, ?, ?)
		ON CONFLICT (id) DO NOTHING`, id, accountID, name, credential, s.unix())
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrPasskeyExists
	}
	return nil
}

// PasskeyByID finds a passkey by its credential id, for signing in, when
// the account isn't known yet.
func (s *Store) PasskeyByID(ctx context.Context, id []byte) (Passkey, error) {
	return scanPasskey(s.db.QueryRowContext(ctx, "SELECT "+passkeyColumns+" FROM passkeys WHERE id = ?", id))
}

// AccountByUserHandle finds the account a passkey says it belongs to.
func (s *Store) AccountByUserHandle(ctx context.Context, handle []byte) (Account, error) {
	if len(handle) == 0 {
		return Account{}, ErrNotFound
	}
	return scanAccount(s.db.QueryRowContext(ctx,
		"SELECT "+accountColumns+" FROM accounts WHERE user_handle = ?", handle))
}

// UsePasskey records a sign-in: the credential's new state (its signature
// counter and flags) and the time.
func (s *Store) UsePasskey(ctx context.Context, id, credential []byte) error {
	res, err := s.db.ExecContext(ctx,
		"UPDATE passkeys SET credential = ?, last_used_at = ? WHERE id = ?", credential, s.unix(), id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// RemovePasskey deletes one of an account's passkeys. The authenticator
// still holds its half, but the server no longer accepts it.
func (s *Store) RemovePasskey(ctx context.Context, accountID int64, id []byte) error {
	res, err := s.db.ExecContext(ctx, "DELETE FROM passkeys WHERE id = ? AND account_id = ?", id, accountID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}
