package store

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"database/sql"
	"errors"
	"strings"
	"time"
)

// Player is a person whose saves are synced.
type Player struct {
	ID   int64
	Name string
}

// Device is a paired client.
type Device struct {
	ID         int64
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

// Pairing is a device waiting to be approved.
type Pairing struct {
	ID        int64
	Code      string
	Name      string
	Kind      string
	ExpiresAt time.Time
	Approved  bool
}

// PairingTTL is how long a pairing code stays valid.
const PairingTTL = 10 * time.Minute

// CreatePlayer adds a player.
func (s *Store) CreatePlayer(ctx context.Context, name string) (Player, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return Player{}, errors.New("store: player name is empty")
	}
	res, err := s.db.ExecContext(ctx,
		"INSERT INTO players (name, created_at) VALUES (?, ?)", name, s.unix())
	if err != nil {
		return Player{}, err
	}
	id, _ := res.LastInsertId()
	return Player{ID: id, Name: name}, nil
}

// Players lists players by name.
func (s *Store) Players(ctx context.Context) ([]Player, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT id, name FROM players ORDER BY name")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Player
	for rows.Next() {
		var p Player
		if err := rows.Scan(&p.ID, &p.Name); err != nil {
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
		b[i] = codeAlphabet[int(b[i])%len(codeAlphabet)]
	}
	return string(b[:4]) + "-" + string(b[4:])
}

// StartPairing registers a device that wants to pair. It returns the code
// to show on the device and the secret the device polls with.
func (s *Store) StartPairing(ctx context.Context, name, kind string) (code, pollSecret string, expires time.Time, err error) {
	name, kind = strings.TrimSpace(name), strings.TrimSpace(kind)
	if name == "" || kind == "" {
		return "", "", time.Time{}, errors.New("store: pairing needs a name and a kind")
	}
	now := s.now()
	expires = now.Add(PairingTTL)
	pollSecret = newSecret()
	// 32^8 codes; a collision with a live code is unlikely but cheap to
	// retry.
	for attempt := 0; attempt < 5; attempt++ {
		code = newPairCode()
		_, err = s.db.ExecContext(ctx, `
			INSERT INTO pairings (code, poll_hash, name, kind, created_at, expires_at)
			VALUES (?, ?, ?, ?, ?, ?)`,
			code, hashSecret(pollSecret), name, kind, now.Unix(), expires.Unix())
		if err == nil {
			return code, pollSecret, expires, nil
		}
	}
	return "", "", time.Time{}, err
}

// PendingPairings lists unexpired, unapproved pairings for the panel.
func (s *Store) PendingPairings(ctx context.Context) ([]Pairing, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, code, name, kind, expires_at FROM pairings
		WHERE approved_at IS NULL AND expires_at > ? ORDER BY created_at`, s.unix())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Pairing
	for rows.Next() {
		var p Pairing
		var exp int64
		if err := rows.Scan(&p.ID, &p.Code, &p.Name, &p.Kind, &exp); err != nil {
			return nil, err
		}
		p.ExpiresAt = time.Unix(exp, 0)
		out = append(out, p)
	}
	return out, rows.Err()
}

// ApprovePairing marks the pairing with this code as approved. The code is
// matched without regard to case or the dash, since people type it.
func (s *Store) ApprovePairing(ctx context.Context, code string) error {
	code = strings.ToUpper(strings.ReplaceAll(strings.TrimSpace(code), "-", ""))
	if len(code) == 8 {
		code = code[:4] + "-" + code[4:]
	}
	res, err := s.db.ExecContext(ctx, `
		UPDATE pairings SET approved_at = ?
		WHERE code = ? AND approved_at IS NULL AND expires_at > ?`,
		s.unix(), code, s.unix())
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
		var approved, deviceID sql.NullInt64
		var expires int64
		err := tx.QueryRowContext(ctx, `
			SELECT id, name, kind, approved_at, device_id, expires_at
			FROM pairings WHERE poll_hash = ?`, hashSecret(pollSecret),
		).Scan(&id, &name, &kind, &approved, &deviceID, &expires)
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

		token = "tsv_" + newSecret()
		now := s.unix()
		res, err := tx.ExecContext(ctx, `
			INSERT INTO devices (name, kind, token_hash, created_at) VALUES (?, ?, ?, ?)`,
			name, kind, hashSecret(token), now)
		if err != nil {
			return err
		}
		dev.ID, _ = res.LastInsertId()
		dev.Name, dev.Kind, dev.CreatedAt = name, kind, time.Unix(now, 0)
		_, err = tx.ExecContext(ctx, "UPDATE pairings SET device_id = ? WHERE id = ?", dev.ID, id)
		return err
	})
	if err != nil {
		return Device{}, "", err
	}
	return dev, token, nil
}

// DeviceByToken authenticates a device and records that it was seen.
func (s *Store) DeviceByToken(ctx context.Context, token string) (Device, error) {
	var d Device
	var created int64
	var seen, revoked sql.NullInt64
	err := s.db.QueryRowContext(ctx, `
		SELECT id, name, kind, created_at, last_seen_at, revoked_at
		FROM devices WHERE token_hash = ?`, hashSecret(token),
	).Scan(&d.ID, &d.Name, &d.Kind, &created, &seen, &revoked)
	if errors.Is(err, sql.ErrNoRows) || revoked.Valid {
		return Device{}, ErrNotFound
	}
	if err != nil {
		return Device{}, err
	}
	d.CreatedAt = time.Unix(created, 0)
	now := s.unix()
	// Only write when it changes by a minute or more, to keep busy clients
	// from turning every request into a write.
	if !seen.Valid || now-seen.Int64 >= 60 {
		if _, err := s.db.ExecContext(ctx, "UPDATE devices SET last_seen_at = ? WHERE id = ?", now, d.ID); err != nil {
			return Device{}, err
		}
		seen = sql.NullInt64{Int64: now, Valid: true}
	}
	t := time.Unix(seen.Int64, 0)
	d.LastSeenAt = &t
	return d, nil
}

// Devices lists all devices, newest first.
func (s *Store) Devices(ctx context.Context) ([]Device, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, name, kind, created_at, last_seen_at, revoked_at
		FROM devices ORDER BY id DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Device
	for rows.Next() {
		var d Device
		var created int64
		var seen, revoked sql.NullInt64
		if err := rows.Scan(&d.ID, &d.Name, &d.Kind, &created, &seen, &revoked); err != nil {
			return nil, err
		}
		d.CreatedAt = time.Unix(created, 0)
		if seen.Valid {
			t := time.Unix(seen.Int64, 0)
			d.LastSeenAt = &t
		}
		d.Revoked = revoked.Valid
		out = append(out, d)
	}
	return out, rows.Err()
}

// RevokeDevice disables a device's token. Its snapshots stay.
func (s *Store) RevokeDevice(ctx context.Context, id int64) error {
	_, err := s.db.ExecContext(ctx,
		"UPDATE devices SET revoked_at = ? WHERE id = ? AND revoked_at IS NULL", s.unix(), id)
	return err
}

// UpsertProfile records a profile a device reported, updating its label.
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

// Profiles lists profiles, optionally for one device (deviceID 0 = all).
func (s *Store) Profiles(ctx context.Context, deviceID int64) ([]Profile, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, device_id, local_id, label, player_id FROM profiles
		WHERE ? = 0 OR device_id = ? ORDER BY device_id, id`, deviceID, deviceID)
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
// nil. Rebinding moves the profile to another player's lines; its sync
// positions on the old player's lines stay and are simply no longer used.
func (s *Store) BindProfile(ctx context.Context, profileID int64, playerID *int64) error {
	res, err := s.db.ExecContext(ctx, "UPDATE profiles SET player_id = ? WHERE id = ?", playerID, profileID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// AdminTokenHash returns the stored hash of the panel's admin token, or ""
// if none has been set.
func (s *Store) AdminTokenHash(ctx context.Context) (string, error) {
	var v string
	err := s.db.QueryRowContext(ctx, "SELECT value FROM settings WHERE key = 'admin_token_hash'").Scan(&v)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return v, err
}

// ResetAdminToken creates a new admin token and returns it in clear, once.
func (s *Store) ResetAdminToken(ctx context.Context) (string, error) {
	token := newSecret()
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO settings (key, value) VALUES ('admin_token_hash', ?)
		ON CONFLICT (key) DO UPDATE SET value = excluded.value`, hashSecret(token))
	return token, err
}

// CheckAdminToken reports whether token is the admin token.
func (s *Store) CheckAdminToken(ctx context.Context, token string) bool {
	h, err := s.AdminTokenHash(ctx)
	return err == nil && h != "" &&
		subtle.ConstantTimeCompare([]byte(h), []byte(hashSecret(token))) == 1
}
