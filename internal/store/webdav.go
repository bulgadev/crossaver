package store

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"

	"github.com/bulgadev/crossaver/internal/manifest"
	"github.com/bulgadev/crossaver/internal/syncrule"
)

// WebDAVProfileLocalID is the profile local_id used by RetroArch Cloud Sync
// WebDAV devices.
const WebDAVProfileLocalID = "retroarch:webdav"

// WebDAVFile is one non-save file stored for RetroArch Cloud Sync (such as a
// save state, core config, thumbnail, or system file).
type WebDAVFile struct {
	PlayerID  int64
	Path      string
	SHA256    string
	MD5       string
	Size      int64
	UpdatedAt time.Time
}

// CreateWebDAVDevice creates a linked RetroArch WebDAV device with a fresh
// device token and binds its profile to playerID (or the account's sole player
// when playerID is 0). The secret token is returned once and only its hash is
// stored.
func (s *Store) CreateWebDAVDevice(ctx context.Context, accountID int64, name string, playerID int64) (Device, Profile, string, error) {
	name, err := validName(name)
	if err != nil {
		return Device{}, Profile{}, "", err
	}
	var dev Device
	var prof Profile
	var token string
	err = s.tx(ctx, func(tx *sql.Tx) error {
		if playerID == 0 {
			rows, err := tx.QueryContext(ctx,
				"SELECT id FROM players WHERE account_id = ? ORDER BY id LIMIT 2", accountID)
			if err != nil {
				return err
			}
			var ids []int64
			for rows.Next() {
				var id int64
				if err := rows.Scan(&id); err != nil {
					rows.Close()
					return err
				}
				ids = append(ids, id)
			}
			rows.Close()
			if err := rows.Err(); err != nil {
				return err
			}
			if len(ids) == 1 {
				playerID = ids[0]
			} else if len(ids) == 0 {
				return ErrNotFound
			}
		} else {
			var owner int64
			err := tx.QueryRowContext(ctx, "SELECT account_id FROM players WHERE id = ?", playerID).Scan(&owner)
			if errors.Is(err, sql.ErrNoRows) || (err == nil && owner != accountID) {
				return ErrNotFound
			}
			if err != nil {
				return err
			}
		}

		token = "cxd_" + newSecret()
		now := s.unix()
		res, err := tx.ExecContext(ctx, `
			INSERT INTO devices (account_id, name, kind, token_hash, created_at)
			VALUES (?, ?, 'retroarch', ?, ?)`,
			accountID, name, hashSecret(token), now)
		if err != nil {
			return err
		}
		devID, _ := res.LastInsertId()
		dev = Device{
			ID:        devID,
			AccountID: accountID,
			Name:      name,
			Kind:      "retroarch",
			CreatedAt: time.Unix(now, 0),
		}

		var bound sql.NullInt64
		if playerID != 0 {
			bound = sql.NullInt64{Int64: playerID, Valid: true}
		}
		pres, err := tx.ExecContext(ctx, `
			INSERT INTO profiles (device_id, local_id, label, player_id, first_seen_at)
			VALUES (?, ?, 'RetroArch Cloud Sync', ?, ?)`,
			devID, WebDAVProfileLocalID, bound, now)
		if err != nil {
			return err
		}
		profID, _ := pres.LastInsertId()
		prof = Profile{
			ID:       profID,
			DeviceID: devID,
			LocalID:  WebDAVProfileLocalID,
			Label:    "RetroArch Cloud Sync",
			PlayerID: nullInt(bound),
		}
		return nil
	})
	if err != nil {
		return Device{}, Profile{}, "", err
	}
	return dev, prof, token, nil
}

// WebDAVProfile ensures the WebDAV profile exists for a RetroArch device and
// returns it. Any other device is ErrNotFound, and gets no profile. If the
// profile is not bound to a player, ErrUnbound is returned.
func (s *Store) WebDAVProfile(ctx context.Context, deviceID int64) (Profile, error) {
	var kind string
	err := s.db.QueryRowContext(ctx, "SELECT kind FROM devices WHERE id = ?", deviceID).Scan(&kind)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && kind != "retroarch") {
		return Profile{}, ErrNotFound
	}
	if err != nil {
		return Profile{}, err
	}
	p, err := s.UpsertProfile(ctx, deviceID, WebDAVProfileLocalID, "RetroArch Cloud Sync")
	if err != nil {
		return Profile{}, err
	}
	if p.PlayerID == nil {
		return p, ErrUnbound
	}
	return p, nil
}

// SetBlobMD5 caches the lowercase hex MD5 digest for a SHA-256 blob hash.
func (s *Store) SetBlobMD5(ctx context.Context, sha256Hash, md5Hash string) error {
	_, err := s.db.ExecContext(ctx,
		"INSERT OR IGNORE INTO blob_md5 (sha256, md5) VALUES (?, ?)", sha256Hash, md5Hash)
	return err
}

// BlobMD5 returns the cached lowercase hex MD5 digest for sha256Hash, or
// ErrNotFound if it hasn't been cached yet.
func (s *Store) BlobMD5(ctx context.Context, sha256Hash string) (string, error) {
	var md5Hash string
	err := s.db.QueryRowContext(ctx,
		"SELECT md5 FROM blob_md5 WHERE sha256 = ?", sha256Hash).Scan(&md5Hash)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrNotFound
	}
	return md5Hash, err
}

// maxWebDAVFiles caps a player's non-save RetroArch files. Empty files
// cost no storage quota, so without it they could pile up without end.
const maxWebDAVFiles = 10_000

// UpsertWebDAVFile stores or updates one non-save file for RetroArch Cloud
// Sync. A new path past maxWebDAVFiles is ErrQuotaExceeded.
func (s *Store) UpsertWebDAVFile(ctx context.Context, playerID int64, path, sha256Hash, md5Hash string, size int64) error {
	return s.tx(ctx, func(tx *sql.Tx) error {
		var exists, count int
		err := tx.QueryRowContext(ctx, `
			SELECT COUNT(*), COALESCE(SUM(path = ?), 0) FROM webdav_files WHERE player_id = ?`,
			path, playerID).Scan(&count, &exists)
		if err != nil {
			return err
		}
		if exists == 0 && count >= maxWebDAVFiles {
			return ErrQuotaExceeded
		}
		_, err = tx.ExecContext(ctx, `
			INSERT INTO webdav_files (player_id, path, sha256, md5, size, updated_at)
			VALUES (?, ?, ?, ?, ?, ?)
			ON CONFLICT (player_id, path) DO UPDATE SET
				sha256 = excluded.sha256,
				md5 = excluded.md5,
				size = excluded.size,
				updated_at = excluded.updated_at`,
			playerID, path, sha256Hash, md5Hash, size, s.unix())
		return err
	})
}

// WebDAVFile looks up one non-save file by path (matching case-insensitively
// as RetroArch Cloud Sync compares keys case-insensitively, preferring an exact
// match).
func (s *Store) WebDAVFile(ctx context.Context, playerID int64, path string) (WebDAVFile, error) {
	var f WebDAVFile
	var updated int64
	err := s.db.QueryRowContext(ctx, `
		SELECT player_id, path, sha256, md5, size, updated_at
		FROM webdav_files
		WHERE player_id = ? AND lower(path) = lower(?)
		ORDER BY path = ? DESC
		LIMIT 1`, playerID, path, path).Scan(
		&f.PlayerID, &f.Path, &f.SHA256, &f.MD5, &f.Size, &updated)
	if errors.Is(err, sql.ErrNoRows) {
		return WebDAVFile{}, ErrNotFound
	}
	if err != nil {
		return WebDAVFile{}, err
	}
	f.UpdatedAt = time.Unix(updated, 0)
	return f, nil
}

// WebDAVFiles lists all non-save RetroArch Cloud Sync files for playerID.
func (s *Store) WebDAVFiles(ctx context.Context, playerID int64) ([]WebDAVFile, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT player_id, path, sha256, md5, size, updated_at
		FROM webdav_files
		WHERE player_id = ?
		ORDER BY path`, playerID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []WebDAVFile
	for rows.Next() {
		var f WebDAVFile
		var updated int64
		if err := rows.Scan(&f.PlayerID, &f.Path, &f.SHA256, &f.MD5, &f.Size, &updated); err != nil {
			return nil, err
		}
		f.UpdatedAt = time.Unix(updated, 0)
		out = append(out, f)
	}
	return out, rows.Err()
}

// DeleteWebDAVFile removes a non-save RetroArch Cloud Sync file.
func (s *Store) DeleteWebDAVFile(ctx context.Context, playerID int64, path string) (bool, error) {
	res, err := s.db.ExecContext(ctx,
		"DELETE FROM webdav_files WHERE player_id = ? AND path = ?", playerID, path)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}

// RetroArchLine is one RetroArch save line with its head snapshot and manifest.
type RetroArchLine struct {
	LineID int64
	GameID string
	Title  string
	Head   Snapshot
}

// RetroArchLines returns every RetroArch game line for playerID that has a
// current snapshot, including each head's full manifest.
func (s *Store) RetroArchLines(ctx context.Context, playerID int64) ([]RetroArchLine, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, game_id, title, head_id
		FROM lines
		WHERE player_id = ? AND game_id LIKE 'retroarch:%' AND head_id IS NOT NULL
		ORDER BY game_id`, playerID)
	if err != nil {
		return nil, err
	}
	type raw struct {
		id     int64
		gameID string
		title  string
		headID int64
	}
	var list []raw
	for rows.Next() {
		var r raw
		if err := rows.Scan(&r.id, &r.gameID, &r.title, &r.headID); err != nil {
			rows.Close()
			return nil, err
		}
		list = append(list, r)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}

	out := make([]RetroArchLine, 0, len(list))
	for _, r := range list {
		head, err := s.snapshot(ctx, s.db, r.headID, true)
		if err != nil {
			return nil, err
		}
		out = append(out, RetroArchLine{
			LineID: r.id,
			GameID: r.gameID,
			Title:  r.title,
			Head:   head,
		})
	}
	return out, nil
}

// RetroArchHead loads the head snapshot (with manifest) for one RetroArch game
// line of playerID.
func (s *Store) RetroArchHead(ctx context.Context, playerID int64, gameID string) (Snapshot, error) {
	var headID sql.NullInt64
	err := s.db.QueryRowContext(ctx,
		"SELECT head_id FROM lines WHERE player_id = ? AND game_id = ?", playerID, gameID).Scan(&headID)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && !headID.Valid) {
		return Snapshot{}, ErrNotFound
	}
	if err != nil {
		return Snapshot{}, err
	}
	return s.snapshot(ctx, s.db, headID.Int64, true)
}

// PutRetroArchSave merges a single uploaded save file into the player's
// RetroArch line for gameID, preserving companion files (such as .rtc next to
// .srm), and runs the sync rule on the result as a device's commit would.
// RetroArch says nothing about which version it edited, so the profile's
// base stands in for it: the last version it uploaded or read
// (AckRetroArchRead). Built on the head, the save becomes the new head;
// built on an older version, it opens a conflict and the head stays.
// changed is false when nothing was stored.
func (s *Store) PutRetroArchSave(ctx context.Context, profileID int64, gameID, title string, entry manifest.Entry) (snap Snapshot, changed bool, err error) {
	if err := ValidateGameID(gameID); err != nil {
		return Snapshot{}, false, err
	}
	err = s.tx(ctx, func(tx *sql.Tx) error {
		st, err := s.loadState(ctx, tx, profileID, gameID, title)
		if err != nil {
			return err
		}
		if st.head != nil {
			head, err := s.snapshot(ctx, tx, st.head.ID, true)
			if err != nil {
				return err
			}
			// The file is the head's already, or the device's version
			// has the head's content (a conflict was settled its way):
			// either way the device holds the head.
			same, err := withFile(head.Manifest, entry)
			if err != nil {
				return err
			}
			if same.Hash() == head.ContentHash || (st.base != nil && st.base.ContentHash == head.ContentHash) {
				if err := s.settle(ctx, tx, profileID, st); err != nil {
					return err
				}
				st.base, st.conflictID = st.head, 0
				if same.Hash() == head.ContentHash {
					snap = head
					return nil
				}
			}
		}

		// The file goes onto the version the device last had, so the
		// companion files it holds come along.
		var onto manifest.Manifest
		if st.base != nil {
			base, err := s.snapshot(ctx, tx, st.base.ID, true)
			if err != nil {
				return err
			}
			onto = base.Manifest
		}
		next, err := withFile(onto, entry)
		if err != nil {
			return err
		}
		req := SyncRequest{ProfileID: profileID, GameID: gameID, GameTitle: title, Local: next}
		switch syncrule.Decide(st.input(next.Hash())) {
		case syncrule.None:
			snap = *st.head
			return s.settle(ctx, tx, profileID, st)

		case syncrule.Push:
			var parent *int64
			if st.head != nil {
				parent = &st.head.ID
			}
			snap, err = s.insertSnapshot(ctx, tx, st.lineID, req, OriginSync, parent, nil)
			if err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, "UPDATE lines SET head_id = ? WHERE id = ?", snap.ID, st.lineID); err != nil {
				return err
			}
			changed = true
			return s.setBase(ctx, tx, profileID, st.lineID, snap.ID)

		case syncrule.Conflict:
			var parent *int64
			if st.base != nil {
				parent = &st.base.ID
			}
			snap, err = s.insertSnapshot(ctx, tx, st.lineID, req, OriginSync, parent, nil)
			if err != nil {
				return err
			}
			changed = true
			return s.branch(ctx, tx, profileID, st, snap.ID)

		default: // Pull, Wait: the device sent back the version it had.
			snap = *st.base
			return nil
		}
	})
	return snap, changed, err
}

// withFile returns m with entry added, replacing a file of the same path in
// any case.
func withFile(m manifest.Manifest, entry manifest.Entry) (manifest.Manifest, error) {
	var entries []manifest.Entry
	for _, e := range m.Entries() {
		if !strings.EqualFold(e.Path, entry.Path) {
			entries = append(entries, e)
		}
	}
	return manifest.New(append(entries, entry))
}

// AckRetroArchRead records that the profile read snapshotID of its
// RetroArch line for gameID, as a device's ack after a pull does, so its
// next upload counts as built on it.
func (s *Store) AckRetroArchRead(ctx context.Context, profileID int64, gameID string, snapshotID int64) error {
	return s.tx(ctx, func(tx *sql.Tx) error {
		st, err := s.loadState(ctx, tx, profileID, gameID, "")
		if err != nil {
			return err
		}
		if st.head != nil && st.head.ID == snapshotID {
			return s.settle(ctx, tx, profileID, st)
		}
		var one int
		err = tx.QueryRowContext(ctx,
			"SELECT 1 FROM snapshots WHERE id = ? AND line_id = ?", snapshotID, st.lineID).Scan(&one)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		return s.setBase(ctx, tx, profileID, st.lineID, snapshotID)
	})
}

// DeleteRetroArchSaveFile removes one companion file from a RetroArch line if
// at least one other file remains on the line. When the file is the line's
// only save, it leaves the line intact (crossaver never deletes saves).
func (s *Store) DeleteRetroArchSaveFile(ctx context.Context, profileID int64, gameID, manifestPath string) (bool, error) {
	if err := ValidateGameID(gameID); err != nil {
		return false, err
	}
	removed := false
	err := s.tx(ctx, func(tx *sql.Tx) error {
		st, err := s.loadState(ctx, tx, profileID, gameID, "")
		if err != nil {
			return err
		}
		if st.head == nil {
			return nil
		}
		head, err := s.snapshot(ctx, tx, st.head.ID, true)
		if err != nil {
			return err
		}
		var kept []manifest.Entry
		found := false
		for _, e := range head.Manifest.Entries() {
			if strings.EqualFold(e.Path, manifestPath) {
				found = true
				continue
			}
			kept = append(kept, e)
		}
		if !found || len(kept) == 0 {
			return nil
		}
		next, err := manifest.New(kept)
		if err != nil {
			return err
		}
		parent := head.ID
		snap, err := s.insertSnapshot(ctx, tx, st.lineID, SyncRequest{
			ProfileID: profileID,
			GameID:    gameID,
			Local:     next,
		}, OriginSync, &parent, nil)
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "UPDATE lines SET head_id = ? WHERE id = ?", snap.ID, st.lineID); err != nil {
			return err
		}
		if err := s.setBase(ctx, tx, profileID, st.lineID, snap.ID); err != nil {
			return err
		}
		removed = true
		return nil
	})
	return removed, err
}
