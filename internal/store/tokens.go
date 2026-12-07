package store

import (
	"context"
	"database/sql"
	"errors"
	"slices"
	"strings"
	"time"
)

// Scopes an access token can have.
const (
	ScopeSavesRead   = "saves:read"   // list games and versions, download
	ScopeSavesWrite  = "saves:write"  // upload
	ScopeDevicesRead = "devices:read" // list devices
)

// Scopes lists every scope, in the order the panel shows them.
var Scopes = []string{ScopeSavesRead, ScopeSavesWrite, ScopeDevicesRead}

// tokenPrefix starts every access token, so secret scanners and people can
// tell one apart from other secrets, device tokens (cxd_) included.
const tokenPrefix = "cxa_"

// AccessToken is a token for the public API, without the secret.
type AccessToken struct {
	ID         int64
	AccountID  int64
	Name       string
	Scopes     []string
	CreatedAt  time.Time
	ExpiresAt  *time.Time
	LastUsedAt *time.Time
}

// Has reports whether the token has scope.
func (t AccessToken) Has(scope string) bool { return slices.Contains(t.Scopes, scope) }

// ErrBadScopes is returned for a token with no scopes or an unknown one.
var ErrBadScopes = errors.New("store: bad scopes")

// CreateAccessToken makes a token and returns it with its secret, which
// isn't stored and can't be shown again.
func (s *Store) CreateAccessToken(ctx context.Context, accountID int64, name string, scopes []string, expires *time.Time) (AccessToken, string, error) {
	name, err := validName(name)
	if err != nil {
		return AccessToken{}, "", err
	}
	if len(scopes) == 0 {
		return AccessToken{}, "", ErrBadScopes
	}
	for _, sc := range scopes {
		if !slices.Contains(Scopes, sc) {
			return AccessToken{}, "", ErrBadScopes
		}
	}
	// Stored in the panel's order, without repeats.
	var ordered []string
	for _, sc := range Scopes {
		if slices.Contains(scopes, sc) {
			ordered = append(ordered, sc)
		}
	}
	secret := tokenPrefix + newSecret()
	t := AccessToken{AccountID: accountID, Name: name, Scopes: ordered, CreatedAt: time.Unix(s.unix(), 0)}
	var exp sql.NullInt64
	if expires != nil {
		e := time.Unix(expires.Unix(), 0)
		t.ExpiresAt, exp = &e, sql.NullInt64{Int64: e.Unix(), Valid: true}
	}
	res, err := s.db.ExecContext(ctx, `
		INSERT INTO access_tokens (account_id, name, token_hash, scopes, created_at, expires_at)
		VALUES (?, ?, ?, ?, ?, ?)`,
		accountID, name, hashSecret(secret), strings.Join(ordered, " "), t.CreatedAt.Unix(), exp)
	if err != nil {
		return AccessToken{}, "", err
	}
	t.ID, _ = res.LastInsertId()
	return t, secret, nil
}

const tokenColumns = "id, account_id, name, scopes, created_at, expires_at, last_used_at"

func scanToken(r scanner) (AccessToken, error) {
	var t AccessToken
	var scopes string
	var created int64
	var expires, used sql.NullInt64
	if err := r.Scan(&t.ID, &t.AccountID, &t.Name, &scopes, &created, &expires, &used); err != nil {
		return AccessToken{}, err
	}
	t.Scopes = strings.Fields(scopes)
	t.CreatedAt = time.Unix(created, 0)
	if expires.Valid {
		e := time.Unix(expires.Int64, 0)
		t.ExpiresAt = &e
	}
	if used.Valid {
		u := time.Unix(used.Int64, 0)
		t.LastUsedAt = &u
	}
	return t, nil
}

// AccessTokens lists an account's tokens, newest first, expired ones
// included.
func (s *Store) AccessTokens(ctx context.Context, accountID int64) ([]AccessToken, error) {
	rows, err := s.db.QueryContext(ctx,
		"SELECT "+tokenColumns+" FROM access_tokens WHERE account_id = ? ORDER BY id DESC", accountID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []AccessToken
	for rows.Next() {
		t, err := scanToken(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// DeleteAccessToken revokes a token for good.
func (s *Store) DeleteAccessToken(ctx context.Context, accountID, id int64) error {
	res, err := s.db.ExecContext(ctx, "DELETE FROM access_tokens WHERE id = ? AND account_id = ?", id, accountID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// AccessTokenBySecret finds the live token a request carries and records
// that it was used. Unknown and expired tokens are ErrNotFound alike.
func (s *Store) AccessTokenBySecret(ctx context.Context, secret string) (AccessToken, error) {
	if !strings.HasPrefix(secret, tokenPrefix) {
		return AccessToken{}, ErrNotFound
	}
	t, err := scanToken(s.db.QueryRowContext(ctx,
		"SELECT "+tokenColumns+" FROM access_tokens WHERE token_hash = ?", hashSecret(secret)))
	if errors.Is(err, sql.ErrNoRows) {
		return AccessToken{}, ErrNotFound
	}
	if err != nil {
		return AccessToken{}, err
	}
	now := s.unix()
	if t.ExpiresAt != nil && t.ExpiresAt.Unix() <= now {
		return AccessToken{}, ErrNotFound
	}
	if _, err := s.db.ExecContext(ctx, "UPDATE access_tokens SET last_used_at = ? WHERE id = ?", now, t.ID); err != nil {
		return AccessToken{}, err
	}
	u := time.Unix(now, 0)
	t.LastUsedAt = &u
	return t, nil
}
