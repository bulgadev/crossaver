package store

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

// Identity is an account at a sign-in provider (Google, GitHub) that signs
// in to a crossaver account.
type Identity struct {
	Provider   string
	Subject    string
	AccountID  int64
	Email      string
	CreatedAt  time.Time
	LastUsedAt *time.Time
}

// SignInWithIdentity finds the account a provider's user signs in to. The
// email must be one the provider has verified.
//
//   - An identity seen before goes to the account it's linked to, whatever
//     its email is now.
//   - A new identity whose email matches an account is linked to it. The
//     provider has checked that its user reads that address, which is the
//     same proof an email sign-in asks for.
//   - Otherwise, with register set, it gets a new account. Without,
//     ErrNotFound.
func (s *Store) SignInWithIdentity(ctx context.Context, provider, subject, email string, register bool) (Account, error) {
	if provider == "" || subject == "" {
		return Account{}, errors.New("store: an identity needs a provider and a subject")
	}
	email, err := NormalizeEmail(email)
	if err != nil {
		return Account{}, err
	}
	var id int64
	err = s.tx(ctx, func(tx *sql.Tx) error {
		err := tx.QueryRowContext(ctx,
			"SELECT account_id FROM identities WHERE provider = ? AND subject = ?", provider, subject).Scan(&id)
		if err == nil {
			_, err = tx.ExecContext(ctx,
				"UPDATE identities SET last_used_at = ? WHERE provider = ? AND subject = ?", s.unix(), provider, subject)
			return err
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		err = tx.QueryRowContext(ctx, "SELECT id FROM accounts WHERE email = ?", email).Scan(&id)
		switch {
		case errors.Is(err, sql.ErrNoRows) && register:
			if id, err = s.createAccount(ctx, tx, email); err != nil {
				return err
			}
		case errors.Is(err, sql.ErrNoRows):
			return ErrNotFound
		case err != nil:
			return err
		}
		_, err = tx.ExecContext(ctx, `
			INSERT INTO identities (provider, subject, account_id, email, created_at, last_used_at)
			VALUES (?, ?, ?, ?, ?, ?)`, provider, subject, id, email, s.unix(), s.unix())
		return err
	})
	if err != nil {
		return Account{}, err
	}
	return s.Account(ctx, id)
}

// Identities lists the provider accounts that sign in to an account.
func (s *Store) Identities(ctx context.Context, accountID int64) ([]Identity, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT provider, subject, account_id, email, created_at, last_used_at
		FROM identities WHERE account_id = ? ORDER BY created_at, provider`, accountID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Identity
	for rows.Next() {
		var i Identity
		var created int64
		var used sql.NullInt64
		if err := rows.Scan(&i.Provider, &i.Subject, &i.AccountID, &i.Email, &created, &used); err != nil {
			return nil, err
		}
		i.CreatedAt = time.Unix(created, 0)
		if used.Valid {
			t := time.Unix(used.Int64, 0)
			i.LastUsedAt = &t
		}
		out = append(out, i)
	}
	return out, rows.Err()
}
