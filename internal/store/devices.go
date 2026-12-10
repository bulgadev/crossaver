package store

import (
	"context"
	"crypto/rand"
	"database/sql"
	"errors"
	"strings"
	"time"
	"unicode"
)

// Player is a person whose saves are synced. An account can hold several,
// for a household that shares one console.
type Player struct {
	ID        int64
	AccountID int64
	Name      string
}

// Device is a paired client.
type Device struct {
	ID         int64
	AccountID  int64
	Name       string
	Kind       string
	CreatedAt  time.Time
	LastSeenAt *time.Time
	Revoked    bool
}

// Profile is one user profile on one device.
type Profile struct {
	ID       int64
	DeviceID int64
	LocalID  string
	Label    string
	PlayerID *int64
}

// PairingTTL is how long a pairing code stays valid.
const PairingTTL = 10 * time.Minute

// maxPendingPairings caps the codes waiting for approval at once. Anyone
// can start a pairing, so this bounds what they can add to the database.
const maxPendingPairings = 10_000

// CreatePlayer adds a player to an account.
func (s *Store) CreatePlayer(ctx context.Context, accountID int64, name string) (Player, error) {
	name, err := validName(name)
	if err != nil {
		return Player{}, err
	}
	res, err := s.db.ExecContext(ctx,
		"INSERT INTO players (account_id, name, created_at) VALUES (?, ?, ?)", accountID, name, s.unix())
	if err != nil {
		return Player{}, err
	}
	id, _ := res.LastInsertId()
	return Player{ID: id, AccountID: accountID, Name: name}, nil
}

// Players lists an account's players by name.
func (s *Store) Players(ctx context.Context, accountID int64) ([]Player, error) {
	rows, err := s.db.QueryContext(ctx,
		"SELECT id, account_id, name FROM players WHERE account_id = ? ORDER BY name", accountID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Player
	for rows.Next() {
		var p Player
		if err := rows.Scan(&p.ID, &p.AccountID, &p.Name); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// pairing codes avoid characters that are easy to misread on a TV.
const codeAlphabet = "ABCDEFGHJKLMNPQRSTUVWXYZ23456789"

func newPairCode() string {
	b := make([]byte, 8)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	for i := range b {
		// 256 is a multiple of 32, so this is uniform.
		b[i] = codeAlphabet[int(b[i])%len(codeAlphabet)]
	}
	return string(b[:4]) + "-" + string(b[4:])
}

// NormalizeCode turns what someone typed into the stored form of a code:
// upper case, with the dash in the middle. Spaces and a missing dash are
// fine.
func NormalizeCode(code string) string {
	code = strings.ToUpper(strings.NewReplacer("-", "", " ", "").Replace(strings.TrimSpace(code)))
	if len(code) == 8 {
		return code[:4] + "-" + code[4:]
	}
	return code
}

// StartPairing registers a device that wants to pair. It returns the code
// to show on the device and the secret the device polls with. The pairing
// belongs to no account until someone approves the code while logged in.
func (s *Store) StartPairing(ctx context.Context, name, kind string) (code, pollSecret string, expires time.Time, err error) {
	name, kind = strings.TrimSpace(name), strings.TrimSpace(kind)
	if name == "" || kind == "" {
		return "", "", time.Time{}, errors.New("store: pairing needs a name and a kind")
	}
	now := s.now()
	expires = now.Add(PairingTTL)
	pollSecret = newSecret()
	err = s.tx(ctx, func(tx *sql.Tx) error {
		// Pairings are short-lived, so starting one clears out the dead.
		if _, err := tx.ExecContext(ctx, `
			DELETE FROM pairings WHERE (approved_at IS NULL AND expires_at <= ?1) OR created_at < ?1 - 86400`,
			now.Unix()); err != nil {
			return err
		}
		var pending int
		if err := tx.QueryRowContext(ctx,
			"SELECT COUNT(*) FROM pairings WHERE approved_at IS NULL").Scan(&pending); err != nil {
			return err
		}
		if pending >= maxPendingPairings {
			return ErrRateLimited
		}
		// 32^8 codes; a collision with a live code is unlikely but cheap
		// to retry.
		var err error
		for attempt := 0; attempt < 5; attempt++ {
			code = newPairCode()
			_, err = tx.ExecContext(ctx, `
				INSERT INTO pairings (code, poll_hash, name, kind, created_at, expires_at)
				VALUES (?, ?, ?, ?, ?, ?)`,
				code, hashSecret(pollSecret), name, kind, now.Unix(), expires.Unix())
			if err == nil {
				return nil
			}
		}
		return err
	})
	if err != nil {
		return "", "", time.Time{}, err
	}
	return code, pollSecret, expires, nil
}

// PendingPairing is a device waiting for its code to be approved.
type PendingPairing struct {
	Code      string
	Name      string
	Kind      string
	ExpiresAt time.Time
}

// PairingByCode finds an unexpired, unapproved pairing, so the link page
// can show which device is asking before anyone approves it.
func (s *Store) PairingByCode(ctx context.Context, code string) (PendingPairing, error) {
	p := PendingPairing{Code: NormalizeCode(code)}
	var exp int64
	err := s.db.QueryRowContext(ctx, `
		SELECT name, kind, expires_at FROM pairings
		WHERE code = ? AND approved_at IS NULL AND expires_at > ?`, p.Code, s.unix(),
	).Scan(&p.Name, &p.Kind, &exp)
	if errors.Is(err, sql.ErrNoRows) {
		return PendingPairing{}, ErrNotFound
	}
	p.ExpiresAt = time.Unix(exp, 0)
	return p, err
}

// ApprovePairing gives the pairing with this code to an account. The
// device gets its token, for that account, the next time it polls.
func (s *Store) ApprovePairing(ctx context.Context, accountID int64, code string) error {
	res, err := s.db.ExecContext(ctx, `
		UPDATE pairings SET approved_at = ?, account_id = ?
		WHERE code = ? AND approved_at IS NULL AND expires_at > ?`,
		s.unix(), accountID, NormalizeCode(code), s.unix())
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// ErrPairingPending means the user has not approved the code yet.
var ErrPairingPending = errors.New("store: pairing not approved yet")

// PollPairing is called by the device. After approval it creates the device
// and returns its token, exactly once.
func (s *Store) PollPairing(ctx context.Context, pollSecret string) (Device, string, error) {
	var dev Device
	var token string
	err := s.tx(ctx, func(tx *sql.Tx) error {
		var id int64
		var name, kind string
		var approved, deviceID, accountID sql.NullInt64
		var expires int64
		err := tx.QueryRowContext(ctx, `
			SELECT id, name, kind, approved_at, device_id, account_id, expires_at
			FROM pairings WHERE poll_hash = ?`, hashSecret(pollSecret),
		).Scan(&id, &name, &kind, &approved, &deviceID, &accountID, &expires)
		if errors.Is(err, sql.ErrNoRows) || (err == nil && deviceID.Valid) {
			// Unknown, or the token was already handed out.
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if !approved.Valid {
			if expires <= s.unix() {
				return ErrNotFound
			}
			return ErrPairingPending
		}

		token = "cxd_" + newSecret()
		now := s.unix()
		res, err := tx.ExecContext(ctx, `
			INSERT INTO devices (account_id, name, kind, token_hash, created_at) VALUES (?, ?, ?, ?, ?)`,
			accountID.Int64, name, kind, hashSecret(token), now)
		if err != nil {
			return err
		}
		dev.ID, _ = res.LastInsertId()
		dev.AccountID, dev.Name, dev.Kind, dev.CreatedAt = accountID.Int64, name, kind, time.Unix(now, 0)
		_, err = tx.ExecContext(ctx, "UPDATE pairings SET device_id = ? WHERE id = ?", dev.ID, id)
		return err
	})
	if err != nil {
		return Device{}, "", err
	}
	return dev, token, nil
}

const deviceColumns = "id, account_id, name, kind, created_at, last_seen_at, revoked_at"

func scanDevice(r scanner) (Device, error) {
	var d Device
	var created int64
	var seen, revoked sql.NullInt64
	if err := r.Scan(&d.ID, &d.AccountID, &d.Name, &d.Kind, &created, &seen, &revoked); err != nil {
		return Device{}, err
	}
	d.CreatedAt = time.Unix(created, 0)
	if seen.Valid {
		t := time.Unix(seen.Int64, 0)
		d.LastSeenAt = &t
	}
	d.Revoked = revoked.Valid
	return d, nil
}

// DeviceByToken authenticates a device and records that it was seen.
func (s *Store) DeviceByToken(ctx context.Context, token string) (Device, error) {
	d, err := scanDevice(s.db.QueryRowContext(ctx,
		"SELECT "+deviceColumns+" FROM devices WHERE token_hash = ?", hashSecret(token)))
	if errors.Is(err, sql.ErrNoRows) || (err == nil && d.Revoked) {
		return Device{}, ErrNotFound
	}
	if err != nil {
		return Device{}, err
	}
	now := s.unix()
	// Only write when it changes by a minute or more, to keep busy clients
	// from turning every request into a write.
	if d.LastSeenAt == nil || now-d.LastSeenAt.Unix() >= 60 {
		if _, err := s.db.ExecContext(ctx, "UPDATE devices SET last_seen_at = ? WHERE id = ?", now, d.ID); err != nil {
			return Device{}, err
		}
		t := time.Unix(now, 0)
		d.LastSeenAt = &t
	}
	return d, nil
}

// Devices lists an account's devices, newest first.
func (s *Store) Devices(ctx context.Context, accountID int64) ([]Device, error) {
	rows, err := s.db.QueryContext(ctx,
		"SELECT "+deviceColumns+" FROM devices WHERE account_id = ? ORDER BY id DESC", accountID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Device
	for rows.Next() {
		d, err := scanDevice(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

// RevokeDevice disables a device's token. Its snapshots stay.
func (s *Store) RevokeDevice(ctx context.Context, accountID, id int64) error {
	res, err := s.db.ExecContext(ctx, `
		UPDATE devices SET revoked_at = ? WHERE id = ? AND account_id = ? AND revoked_at IS NULL`,
		s.unix(), id, accountID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// ErrBadName is returned for a device or player name that's empty, longer
// than 64 bytes, or has control characters in it.
var ErrBadName = errors.New("store: bad name")

// validName trims a name people chose and checks it.
func validName(name string) (string, error) {
	name = strings.TrimSpace(name)
	if name == "" || len(name) > 64 || strings.IndexFunc(name, unicode.IsControl) >= 0 {
		return "", ErrBadName
	}
	return name, nil
}

// RenameDevice changes a linked device's name. Devices send their name
// only when they pair, so a new name sticks.
func (s *Store) RenameDevice(ctx context.Context, accountID, id int64, name string) error {
	name, err := validName(name)
	if err != nil {
		return err
	}
	res, err := s.db.ExecContext(ctx, `
		UPDATE devices SET name = ? WHERE id = ? AND account_id = ? AND revoked_at IS NULL`,
		name, id, accountID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// UpsertProfile records a profile a device reported, updating its label.
// The device is already authenticated, so no account check is needed.
func (s *Store) UpsertProfile(ctx context.Context, deviceID int64, localID, label string) (Profile, error) {
	localID = strings.TrimSpace(localID)
	if localID == "" || len(localID) > 128 {
		return Profile{}, errors.New("store: bad profile id")
	}
	if len(label) > 128 {
		label = label[:128]
	}
	var p Profile
	var player sql.NullInt64
	err := s.db.QueryRowContext(ctx, `
		INSERT INTO profiles (device_id, local_id, label, first_seen_at) VALUES (?, ?, ?, ?)
		ON CONFLICT (device_id, local_id) DO UPDATE SET
			label = CASE WHEN excluded.label = '' THEN profiles.label ELSE excluded.label END
		RETURNING id, device_id, local_id, label, player_id`,
		deviceID, localID, label, s.unix(),
	).Scan(&p.ID, &p.DeviceID, &p.LocalID, &p.Label, &player)
	p.PlayerID = nullInt(player)
	return p, err
}

// Profiles lists an account's profiles, optionally for one device
// (deviceID 0 = all devices).
func (s *Store) Profiles(ctx context.Context, accountID, deviceID int64) ([]Profile, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT p.id, p.device_id, p.local_id, p.label, p.player_id
		FROM profiles p JOIN devices d ON d.id = p.device_id
		WHERE d.account_id = ? AND (? = 0 OR p.device_id = ?)
		ORDER BY p.device_id, p.id`, accountID, deviceID, deviceID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Profile
	for rows.Next() {
		var p Profile
		var player sql.NullInt64
		if err := rows.Scan(&p.ID, &p.DeviceID, &p.LocalID, &p.Label, &player); err != nil {
			return nil, err
		}
		p.PlayerID = nullInt(player)
		out = append(out, p)
	}
	return out, rows.Err()
}

// BindProfile links a profile to a player, or unlinks it when playerID is
// nil. Both must belong to the account. Rebinding moves the profile to
// another player's lines; its sync positions on the old player's lines
// stay and are simply no longer used.
func (s *Store) BindProfile(ctx context.Context, accountID, profileID int64, playerID *int64) error {
	return s.tx(ctx, func(tx *sql.Tx) error {
		var owner int64
		err := tx.QueryRowContext(ctx, `
			SELECT d.account_id FROM profiles p JOIN devices d ON d.id = p.device_id
			WHERE p.id = ?`, profileID).Scan(&owner)
		if errors.Is(err, sql.ErrNoRows) || (err == nil && owner != accountID) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if playerID != nil {
			err := tx.QueryRowContext(ctx,
				"SELECT account_id FROM players WHERE id = ?", *playerID).Scan(&owner)
			if errors.Is(err, sql.ErrNoRows) || (err == nil && owner != accountID) {
				return ErrNotFound
			}
			if err != nil {
				return err
			}
		}
		_, err = tx.ExecContext(ctx, "UPDATE profiles SET player_id = ? WHERE id = ?", playerID, profileID)
		return err
	})
}
