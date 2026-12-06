package store

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"database/sql"
	"errors"
	"fmt"
	"math/big"
	"strings"
	"time"
)

// Account is someone who logs in. Players, devices and everything they
// sync belong to one account.
type Account struct {
	ID        int64
	Email     string
	Owner     bool
	CreatedAt time.Time
}

const (
	// SessionTTL is how long a browser stays logged in.
	SessionTTL = 30 * 24 * time.Hour
	// LoginTTL is how long a sign-in email's link and code work.
	LoginTTL = 15 * time.Minute
	// loginsPerHour caps sign-in emails per address, so the form can't be
	// used to flood someone's inbox.
	loginsPerHour = 5
	// codeAttempts is how many wrong codes end a sign-in.
	codeAttempts = 5
)

var (
	// ErrSetupDone means the server already has an owner.
	ErrSetupDone = errors.New("store: this server already has an owner")
	// ErrEmailTaken means another account uses that address.
	ErrEmailTaken = errors.New("store: that email address belongs to another account")
	// ErrRateLimited means too many sign-in emails were asked for.
	ErrRateLimited = errors.New("store: too many sign-in attempts, try again later")
	// ErrWrongCode means the code didn't match; the sign-in can be tried
	// again until its attempts run out.
	ErrWrongCode = errors.New("store: wrong code")
)

// NormalizeEmail lowercases and checks an address. It is deliberately
// loose: the real check is whether mail arrives.
func NormalizeEmail(email string) (string, error) {
	email = strings.ToLower(strings.TrimSpace(email))
	local, domain, ok := strings.Cut(email, "@")
	if !ok || local == "" || domain == "" || strings.Contains(domain, "@") ||
		!strings.Contains(domain, ".") || len(email) > 254 {
		return "", fmt.Errorf("store: %q is not an email address", email)
	}
	for _, c := range email {
		if c <= ' ' || c == 0x7f {
			return "", fmt.Errorf("store: %q is not an email address", email)
		}
	}
	return email, nil
}

const accountColumns = "id, COALESCE(email, ''), is_owner, created_at"

func scanAccount(r scanner) (Account, error) {
	var a Account
	var created int64
	err := r.Scan(&a.ID, &a.Email, &a.Owner, &created)
	if errors.Is(err, sql.ErrNoRows) {
		return Account{}, ErrNotFound
	}
	a.CreatedAt = time.Unix(created, 0)
	return a, err
}

// Account loads an account by id.
func (s *Store) Account(ctx context.Context, id int64) (Account, error) {
	return scanAccount(s.db.QueryRowContext(ctx, "SELECT "+accountColumns+" FROM accounts WHERE id = ?", id))
}

// Owner loads the server's owner account.
func (s *Store) Owner(ctx context.Context) (Account, error) {
	return scanAccount(s.db.QueryRowContext(ctx,
		"SELECT "+accountColumns+" FROM accounts WHERE is_owner = 1 ORDER BY id LIMIT 1"))
}

// AccountByEmail loads the account with this address.
func (s *Store) AccountByEmail(ctx context.Context, email string) (Account, error) {
	email, err := NormalizeEmail(email)
	if err != nil {
		return Account{}, ErrNotFound
	}
	return scanAccount(s.db.QueryRowContext(ctx, "SELECT "+accountColumns+" FROM accounts WHERE email = ?", email))
}

// CreateAccount adds an account, with one player named after the address.
// Whether anyone may is the caller's decision (registration open, or an
// invitation).
func (s *Store) CreateAccount(ctx context.Context, email string) (Account, error) {
	email, err := NormalizeEmail(email)
	if err != nil {
		return Account{}, err
	}
	var id int64
	err = s.tx(ctx, func(tx *sql.Tx) error {
		id, err = s.createAccount(ctx, tx, email)
		return err
	})
	if err != nil {
		return Account{}, err
	}
	return s.Account(ctx, id)
}

// createAccount adds an account for a normalized address, with its first
// player.
func (s *Store) createAccount(ctx context.Context, tx *sql.Tx, email string) (int64, error) {
	var id int64
	err := tx.QueryRowContext(ctx, `
		INSERT INTO accounts (email, created_at) VALUES (?, ?)
		ON CONFLICT (email) DO NOTHING RETURNING id`, email, s.unix()).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, ErrEmailTaken
	}
	if err != nil {
		return 0, err
	}
	return id, s.ensurePlayer(ctx, tx, id, email)
}

// ensurePlayer gives an account its first player, so a device linked to a
// new account has someone to sync for. The name is the address's local
// part; it only shows once a second player exists.
func (s *Store) ensurePlayer(ctx context.Context, tx *sql.Tx, accountID int64, email string) error {
	var n int
	if err := tx.QueryRowContext(ctx, "SELECT COUNT(*) FROM players WHERE account_id = ?", accountID).Scan(&n); err != nil {
		return err
	}
	if n > 0 {
		return nil
	}
	name, _, _ := strings.Cut(email, "@")
	if len(name) > 64 {
		name = name[:64]
	}
	_, err := tx.ExecContext(ctx,
		"INSERT INTO players (account_id, name, created_at) VALUES (?, ?, ?)", accountID, name, s.unix())
	return err
}

// NeedsSetup reports whether the server has no owner with an email yet.
// Until it does, the panel only offers first-run setup.
func (s *Store) NeedsSetup(ctx context.Context) (bool, error) {
	var n int
	err := s.db.QueryRowContext(ctx,
		"SELECT COUNT(*) FROM accounts WHERE is_owner = 1 AND email IS NOT NULL").Scan(&n)
	return n == 0, err
}

// NewSetupCode makes the one-time code that first-run setup asks for, and
// replaces any earlier one. The server prints it in its log, so only
// someone who can read the log can claim a fresh server.
func (s *Store) NewSetupCode(ctx context.Context) (string, error) {
	code := newPairCode()
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO settings (key, value) VALUES ('setup_code_hash', ?)
		ON CONFLICT (key) DO UPDATE SET value = excluded.value`, hashSecret(code))
	return code, err
}

// CheckSetupCode reports whether code is the current setup code.
func (s *Store) CheckSetupCode(ctx context.Context, code string) bool {
	var h string
	err := s.db.QueryRowContext(ctx, "SELECT value FROM settings WHERE key = 'setup_code_hash'").Scan(&h)
	return err == nil && subtle.ConstantTimeCompare([]byte(h), []byte(hashSecret(NormalizeCode(code)))) == 1
}

// ClaimOwner finishes first-run setup: it gives the owner account its
// email, creating the account on a fresh server or claiming the one an
// upgrade from schema version 1 made. The setup code stops working.
func (s *Store) ClaimOwner(ctx context.Context, email string) (Account, error) {
	email, err := NormalizeEmail(email)
	if err != nil {
		return Account{}, err
	}
	var id int64
	err = s.tx(ctx, func(tx *sql.Tx) error {
		var claimed int
		if err := tx.QueryRowContext(ctx,
			"SELECT COUNT(*) FROM accounts WHERE is_owner = 1 AND email IS NOT NULL").Scan(&claimed); err != nil {
			return err
		}
		if claimed > 0 {
			return ErrSetupDone
		}
		var taken int
		if err := tx.QueryRowContext(ctx, "SELECT COUNT(*) FROM accounts WHERE email = ?", email).Scan(&taken); err != nil {
			return err
		}
		if taken > 0 {
			return ErrEmailTaken
		}
		err := tx.QueryRowContext(ctx,
			"SELECT id FROM accounts WHERE is_owner = 1 ORDER BY id LIMIT 1").Scan(&id)
		switch {
		case errors.Is(err, sql.ErrNoRows):
			res, err := tx.ExecContext(ctx,
				"INSERT INTO accounts (email, is_owner, created_at) VALUES (?, 1, ?)", email, s.unix())
			if err != nil {
				return err
			}
			id, _ = res.LastInsertId()
		case err != nil:
			return err
		default:
			if _, err := tx.ExecContext(ctx, "UPDATE accounts SET email = ? WHERE id = ?", email, id); err != nil {
				return err
			}
		}
		if err := s.ensurePlayer(ctx, tx, id, email); err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, "DELETE FROM settings WHERE key = 'setup_code_hash'")
		return err
	})
	if err != nil {
		return Account{}, err
	}
	return s.Account(ctx, id)
}

// CreateSession logs an account in and returns the cookie value.
func (s *Store) CreateSession(ctx context.Context, accountID int64) (string, time.Time, error) {
	token := newSecret()
	now := s.now()
	expires := now.Add(SessionTTL)
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO sessions (account_id, token_hash, created_at, expires_at, last_seen_at)
		VALUES (?, ?, ?, ?, ?)`, accountID, hashSecret(token), now.Unix(), expires.Unix(), now.Unix())
	if err != nil {
		return "", time.Time{}, err
	}
	return token, expires, nil
}

// SessionAccount returns the account a session cookie belongs to.
func (s *Store) SessionAccount(ctx context.Context, token string) (Account, error) {
	var sessionID, seen int64
	var a Account
	var created int64
	err := s.db.QueryRowContext(ctx, `
		SELECT s.id, s.last_seen_at, a.id, COALESCE(a.email, ''), a.is_owner, a.created_at
		FROM sessions s JOIN accounts a ON a.id = s.account_id
		WHERE s.token_hash = ? AND s.expires_at > ?`, hashSecret(token), s.unix(),
	).Scan(&sessionID, &seen, &a.ID, &a.Email, &a.Owner, &created)
	if errors.Is(err, sql.ErrNoRows) {
		return Account{}, ErrNotFound
	}
	if err != nil {
		return Account{}, err
	}
	a.CreatedAt = time.Unix(created, 0)
	if now := s.unix(); now-seen >= 60 {
		if _, err := s.db.ExecContext(ctx, "UPDATE sessions SET last_seen_at = ? WHERE id = ?", now, sessionID); err != nil {
			return Account{}, err
		}
	}
	return a, nil
}

// DeleteSession logs a browser out.
func (s *Store) DeleteSession(ctx context.Context, token string) error {
	_, err := s.db.ExecContext(ctx, "DELETE FROM sessions WHERE token_hash = ?", hashSecret(token))
	return err
}

// Login is a sign-in in progress: what goes in the email, and what the
// asking browser keeps in a cookie.
type Login struct {
	Email   string
	Link    string // secret for the emailed link
	Code    string // six digits, "123456"
	Browser string // secret for the cookie of the browser that asked
}

func newCode() string {
	n, err := rand.Int(rand.Reader, big.NewInt(1_000_000))
	if err != nil {
		panic(err)
	}
	return fmt.Sprintf("%06d", n.Int64())
}

// codeHash salts a code with the browser secret, which only the browser
// that asked for the code has. A six-digit code alone would fall to a
// lookup table if the database leaked.
func codeHash(browser, code string) string { return hashSecret(browser + ":" + code) }

// StartLogin makes a sign-in for an address. It doesn't check that an
// account exists: the caller decides whether to send the email.
func (s *Store) StartLogin(ctx context.Context, email string) (Login, error) {
	email, err := NormalizeEmail(email)
	if err != nil {
		return Login{}, err
	}
	l := Login{Email: email, Link: newSecret(), Code: newCode(), Browser: newSecret()}
	now := s.unix()
	err = s.tx(ctx, func(tx *sql.Tx) error {
		var recent int
		if err := tx.QueryRowContext(ctx,
			"SELECT COUNT(*) FROM login_tokens WHERE email = ? AND created_at > ?", email, now-3600,
		).Scan(&recent); err != nil {
			return err
		}
		if recent >= loginsPerHour {
			return ErrRateLimited
		}
		// Old rows only matter for the rate limit above.
		if _, err := tx.ExecContext(ctx, "DELETE FROM login_tokens WHERE created_at < ?", now-24*3600); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `
			INSERT INTO login_tokens (email, link_hash, code_hash, browser_hash, created_at, expires_at)
			VALUES (?, ?, ?, ?, ?, ?)`,
			email, hashSecret(l.Link), codeHash(l.Browser, l.Code), hashSecret(l.Browser),
			now, now+int64(LoginTTL/time.Second))
		return err
	})
	if err != nil {
		return Login{}, err
	}
	return l, nil
}

// FinishLoginLink uses an emailed link and returns its address. A link
// works once.
func (s *Store) FinishLoginLink(ctx context.Context, link string) (string, error) {
	var email string
	err := s.tx(ctx, func(tx *sql.Tx) error {
		var id int64
		err := tx.QueryRowContext(ctx, `
			SELECT id, email FROM login_tokens
			WHERE link_hash = ? AND used_at IS NULL AND expires_at > ? AND attempts < ?`,
			hashSecret(link), s.unix(), codeAttempts).Scan(&id, &email)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, "UPDATE login_tokens SET used_at = ? WHERE id = ?", s.unix(), id)
		return err
	})
	return email, err
}

// FinishLoginCode checks a typed code against the sign-in this browser
// started. Wrong codes count against the sign-in; after five it's dead.
func (s *Store) FinishLoginCode(ctx context.Context, browser, code string) (string, error) {
	code = strings.NewReplacer(" ", "", "-", "").Replace(strings.TrimSpace(code))
	var email string
	var wrong bool
	err := s.tx(ctx, func(tx *sql.Tx) error {
		var id int64
		var stored string
		err := tx.QueryRowContext(ctx, `
			SELECT id, email, code_hash FROM login_tokens
			WHERE browser_hash = ? AND used_at IS NULL AND expires_at > ? AND attempts < ?`,
			hashSecret(browser), s.unix(), codeAttempts).Scan(&id, &email, &stored)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if subtle.ConstantTimeCompare([]byte(stored), []byte(codeHash(browser, code))) != 1 {
			wrong = true
			_, err := tx.ExecContext(ctx, "UPDATE login_tokens SET attempts = attempts + 1 WHERE id = ?", id)
			return err
		}
		_, err = tx.ExecContext(ctx, "UPDATE login_tokens SET used_at = ? WHERE id = ?", s.unix(), id)
		return err
	})
	if err == nil && wrong {
		return "", ErrWrongCode
	}
	return email, err
}
