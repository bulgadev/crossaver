package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/bulgadev/crossaver/internal/manifest"
	"github.com/bulgadev/crossaver/internal/syncrule"
)

// ErrUnbound means the profile is not linked to a player yet, so the server
// does not know whose save this is. Nothing is stored or sent.
var ErrUnbound = errors.New("store: profile is not bound to a player")

// ErrRetry means the line changed between planning and committing in a way
// that needs a fresh plan. Nothing was stored.
var ErrRetry = errors.New("store: line changed, plan again")

// ErrMissingBlobs means a commit referred to a blob the account doesn't
// hold a claim on (for example, an old uncommitted upload was pruned).
var ErrMissingBlobs = errors.New("store: missing blobs")

// Where a snapshot came from.
const (
	OriginSync    = "sync"    // a device sent it
	OriginChoice  = "choice"  // kept when two devices' saves differed
	OriginRestore = "restore" // an earlier snapshot used again
	OriginUpload  = "upload"  // sent from the panel
	OriginAPI     = "api"     // sent with an access token
)

// ErrNotCurrent means an upload was made from a version that's no longer
// the current one. Nothing was stored.
var ErrNotCurrent = errors.New("store: base is not the current version")

// Snapshot is one stored version of a save.
type Snapshot struct {
	ID            int64
	LineID        int64
	ContentHash   string
	TotalSize     int64
	FileCount     int
	ParentID      *int64
	MergeParentID *int64
	ProfileID     *int64
	GameVersion   string
	Pinned        bool
	Note          string
	Origin        string // one of the Origin constants
	CreatedAt     time.Time

	// Filled in by queries that need it.
	Manifest     manifest.Manifest
	ProfileLabel string
	DeviceName   string
}

func (s *Snapshot) rule() *syncrule.Snapshot {
	if s == nil {
		return nil
	}
	return &syncrule.Snapshot{ID: s.ID, ContentHash: s.ContentHash}
}

// SyncRequest is what a device reports for one game on one profile.
type SyncRequest struct {
	ProfileID    int64
	GameID       string
	GameTitle    string
	Local        manifest.Manifest
	GameVersion  string
	RequireBlobs bool // check inside Commit's transaction that the account holds every blob
}

// Plan is the server's answer to a SyncRequest.
type Plan struct {
	Action syncrule.Action
	LineID int64
	// Head is set for Pull, with its manifest.
	Head *Snapshot
}

// ErrBadGameID is wrapped by ValidateGameID's errors.
var ErrBadGameID = errors.New("store: bad game id")

// ValidateGameID checks "<platform>:<id>" with a known platform and valid id
// characters (uppercase hex/dash for title IDs, uppercase alphanumeric/dash for
// product codes such as GameCube, PSP and PS2).
func ValidateGameID(id string) error {
	platform, title, ok := strings.Cut(id, ":")
	if !ok || title == "" || len(title) > 64 {
		return fmt.Errorf("%w %q", ErrBadGameID, id)
	}
	hexOnly := true
	switch platform {
	case "switch", "wiiu", "wii", "3ds", "retroarch", "n64":
	case "gc", "psp", "ps2":
		hexOnly = false
	default:
		return fmt.Errorf("%w %q: unknown platform %q", ErrBadGameID, id, platform)
	}
	for _, c := range title {
		if hexOnly {
			if !(c >= '0' && c <= '9' || c >= 'A' && c <= 'F' || c == '-') {
				return fmt.Errorf("%w %q (use uppercase hex)", ErrBadGameID, id)
			}
		} else {
			if !(c >= '0' && c <= '9' || c >= 'A' && c <= 'Z' || c == '-') {
				return fmt.Errorf("%w %q (use uppercase letters, digits or -)", ErrBadGameID, id)
			}
		}
	}
	return nil
}

// state is the rule's input, loaded inside a transaction.
type state struct {
	accountID  int64
	lineID     int64
	head       *Snapshot
	base       *Snapshot
	conflictID int64 // 0 = none open
}

func (st state) input(local string) syncrule.Input {
	return syncrule.Input{
		Local:      local,
		Base:       st.base.rule(),
		Head:       st.head.rule(),
		InConflict: st.conflictID != 0,
	}
}

// PlanSync decides what the device should do. The only writes it makes are
// bookkeeping: creating the line on first contact, and recording that a
// device already holds the head.
func (s *Store) PlanSync(ctx context.Context, req SyncRequest) (Plan, error) {
	if err := ValidateGameID(req.GameID); err != nil {
		return Plan{}, err
	}
	var plan Plan
	err := s.tx(ctx, func(tx *sql.Tx) error {
		st, err := s.loadState(ctx, tx, req.ProfileID, req.GameID, req.GameTitle)
		if err != nil {
			return err
		}
		plan.LineID = st.lineID
		plan.Action = syncrule.Decide(st.input(req.Local.Hash()))

		switch plan.Action {
		case syncrule.None:
			if !req.Local.Empty() {
				return s.settle(ctx, tx, req.ProfileID, st)
			}
		case syncrule.Pull:
			head, err := s.snapshot(ctx, tx, st.head.ID, true)
			if err != nil {
				return err
			}
			plan.Head = &head
		}
		return nil
	})
	return plan, err
}

// CommitResult says what a commit did.
type CommitResult struct {
	Action   syncrule.Action // Push, Conflict or None
	Snapshot *Snapshot       // the stored snapshot, for Push and Conflict
}

// Commit stores the device's save after its blobs were uploaded. The rule
// runs again here, inside the transaction, so a push that lost a race
// with another device becomes a conflict instead of overwriting the head.
// The caller must check that every blob in req.Local exists first.
func (s *Store) Commit(ctx context.Context, req SyncRequest) (CommitResult, error) {
	if err := ValidateGameID(req.GameID); err != nil {
		return CommitResult{}, err
	}
	if req.Local.Empty() {
		return CommitResult{}, errors.New("store: cannot commit an empty save")
	}
	var res CommitResult
	err := s.tx(ctx, func(tx *sql.Tx) error {
		st, err := s.loadState(ctx, tx, req.ProfileID, req.GameID, req.GameTitle)
		if err != nil {
			return err
		}
		res.Action = syncrule.Decide(st.input(req.Local.Hash()))

		switch res.Action {
		case syncrule.None:
			return s.settle(ctx, tx, req.ProfileID, st)

		case syncrule.Push:
			if req.RequireBlobs {
				if err := s.requireAccountBlobs(ctx, tx, st.accountID, req.Local); err != nil {
					return err
				}
			}
			var parent *int64
			if st.head != nil {
				parent = &st.head.ID
			}
			snap, err := s.insertSnapshot(ctx, tx, st.lineID, req, OriginSync, parent, nil)
			if err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, "UPDATE lines SET head_id = ? WHERE id = ?", snap.ID, st.lineID); err != nil {
				return err
			}
			res.Snapshot = &snap
			return s.setBase(ctx, tx, req.ProfileID, st.lineID, snap.ID)

		case syncrule.Conflict:
			if req.RequireBlobs {
				if err := s.requireAccountBlobs(ctx, tx, st.accountID, req.Local); err != nil {
					return err
				}
			}
			var parent *int64
			if st.base != nil {
				parent = &st.base.ID
			}
			snap, err := s.insertSnapshot(ctx, tx, st.lineID, req, OriginSync, parent, nil)
			if err != nil {
				return err
			}
			res.Snapshot = &snap
			return s.branch(ctx, tx, req.ProfileID, st, snap.ID)

		default: // Pull, Wait: the device's picture is out of date.
			return ErrRetry
		}
	})
	return res, err
}

// Ack records that a profile now holds snapshotID, after a pull. localHash
// is the content hash of what the device wrote; it must match the snapshot,
// so a half-written restore never counts as synced.
func (s *Store) Ack(ctx context.Context, profileID, lineID, snapshotID int64, localHash string) error {
	return s.tx(ctx, func(tx *sql.Tx) error {
		if _, err := s.lineForProfile(ctx, tx, profileID, lineID); err != nil {
			return err
		}
		var hash string
		err := tx.QueryRowContext(ctx,
			"SELECT content_hash FROM snapshots WHERE id = ? AND line_id = ?", snapshotID, lineID).Scan(&hash)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if hash != localHash {
			return fmt.Errorf("store: device content %s does not match snapshot %d", localHash, snapshotID)
		}
		return s.setBase(ctx, tx, profileID, lineID, snapshotID)
	})
}

// ResolveConflict ends a conflict by making a new head with the content of
// either the current head or the conflict's branch. Both stay in history:
// the new snapshot has the head as parent and the branch as merge parent,
// which also makes every device on either side see the new head as a
// descendant of what it holds.
func (s *Store) ResolveConflict(ctx context.Context, accountID, conflictID int64, keepBranch bool) (Snapshot, error) {
	var out Snapshot
	err := s.tx(ctx, func(tx *sql.Tx) error {
		var lineID, branchID int64
		var headID sql.NullInt64
		err := tx.QueryRowContext(ctx, `
			SELECT c.line_id, c.branch_id, l.head_id
			FROM conflicts c JOIN lines l ON l.id = c.line_id
			WHERE c.id = ? AND c.resolved_at IS NULL AND c.line_id IN (`+accountLines+`)`,
			conflictID, accountID,
		).Scan(&lineID, &branchID, &headID)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if !headID.Valid {
			return errors.New("store: conflict on a line without a head")
		}

		keep := headID.Int64
		resolution := "kept_head"
		if keepBranch {
			keep, resolution = branchID, "kept_branch"
		}
		src, err := s.snapshot(ctx, tx, keep, true)
		if err != nil {
			return err
		}
		out, err = s.insertSnapshot(ctx, tx, lineID, SyncRequest{Local: src.Manifest, GameVersion: src.GameVersion},
			OriginChoice, &headID.Int64, &branchID)
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "UPDATE lines SET head_id = ? WHERE id = ?", out.ID, lineID); err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `
			UPDATE conflicts SET resolved_at = ?, resolution = ?, result_id = ? WHERE id = ?`,
			s.unix(), resolution, out.ID, conflictID)
		return err
	})
	return out, err
}

// Restore makes an older snapshot the head again, as a new snapshot on top
// of the current head. History is never rewritten.
func (s *Store) Restore(ctx context.Context, accountID, snapshotID int64) (Snapshot, error) {
	var out Snapshot
	err := s.tx(ctx, func(tx *sql.Tx) error {
		if err := ownsSnapshot(ctx, tx, accountID, snapshotID); err != nil {
			return err
		}
		src, err := s.snapshot(ctx, tx, snapshotID, true)
		if err != nil {
			return err
		}
		var headID sql.NullInt64
		if err := tx.QueryRowContext(ctx, "SELECT head_id FROM lines WHERE id = ?", src.LineID).Scan(&headID); err != nil {
			return err
		}
		if headID.Valid && headID.Int64 == src.ID {
			out = src
			return nil
		}
		out, err = s.insertSnapshot(ctx, tx, src.LineID, SyncRequest{Local: src.Manifest, GameVersion: src.GameVersion},
			OriginRestore, nullInt(headID), nil)
		if err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, "UPDATE lines SET head_id = ? WHERE id = ?", out.ID, src.LineID)
		return err
	})
	return out, err
}

// Upload makes an uploaded save the line's current snapshot, on top of
// the current head, the way Restore does. origin says who sent it. With
// base set, the upload counts only if base is still the head; otherwise
// it's ErrNotCurrent. Every blob in m must already belong to the account.
// An upload identical to the head changes nothing and returns the head.
// An open conflict stays open: choosing "keep the current save" then
// keeps the upload.
func (s *Store) Upload(ctx context.Context, accountID, lineID int64, m manifest.Manifest, origin string, base *int64) (Snapshot, bool, error) {
	var out Snapshot
	changed := false
	err := s.tx(ctx, func(tx *sql.Tx) error {
		var headID sql.NullInt64
		err := tx.QueryRowContext(ctx,
			"SELECT head_id FROM lines WHERE id = ? AND id IN ("+accountLines+")", lineID, accountID).Scan(&headID)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if base != nil && (!headID.Valid || headID.Int64 != *base) {
			return ErrNotCurrent
		}
		var gameVersion string
		if headID.Valid {
			head, err := s.snapshot(ctx, tx, headID.Int64, false)
			if err != nil {
				return err
			}
			if head.ContentHash == m.Hash() {
				out = head
				return nil
			}
			// The upload says nothing about the game's version; the
			// head's is the best guess, as it's usually the same game.
			gameVersion = head.GameVersion
		}
		for _, e := range m.Entries() {
			var one int
			err := tx.QueryRowContext(ctx,
				"SELECT 1 FROM account_blobs WHERE account_id = ? AND hash = ?", accountID, e.SHA256).Scan(&one)
			if errors.Is(err, sql.ErrNoRows) {
				return fmt.Errorf("store: upload refers to blob %s the account doesn't have", e.SHA256)
			}
			if err != nil {
				return err
			}
		}
		out, err = s.insertSnapshot(ctx, tx, lineID, SyncRequest{Local: m, GameVersion: gameVersion},
			origin, nullInt(headID), nil)
		if err != nil {
			return err
		}
		changed = true
		_, err = tx.ExecContext(ctx, "UPDATE lines SET head_id = ? WHERE id = ?", out.ID, lineID)
		return err
	})
	return out, changed, err
}

// loadState finds (or creates) the line for this profile and game and reads
// everything the rule needs.
func (s *Store) loadState(ctx context.Context, tx *sql.Tx, profileID int64, gameID, title string) (state, error) {
	var st state
	var playerID, accountID sql.NullInt64
	err := tx.QueryRowContext(ctx, `
		SELECT p.player_id, pl.account_id
		FROM profiles p LEFT JOIN players pl ON pl.id = p.player_id
		WHERE p.id = ?`, profileID).Scan(&playerID, &accountID)
	if errors.Is(err, sql.ErrNoRows) {
		return st, ErrNotFound
	}
	if err != nil {
		return st, err
	}
	if !playerID.Valid {
		return st, ErrUnbound
	}
	st.accountID = accountID.Int64

	if len(title) > 200 {
		title = title[:200]
	}
	// The newest title a device reports wins, so a console that reads the
	// real name replaces an emulator's guess. Titles are per line, so one
	// account can't name a game for another.
	var headID sql.NullInt64
	err = tx.QueryRowContext(ctx, `
		INSERT INTO lines (player_id, game_id, title) VALUES (?, ?, ?)
		ON CONFLICT (player_id, game_id) DO UPDATE SET
			title = CASE WHEN excluded.title = '' THEN lines.title ELSE excluded.title END
		RETURNING id, head_id`, playerID.Int64, gameID, title,
	).Scan(&st.lineID, &headID)
	if err != nil {
		return st, err
	}

	if headID.Valid {
		h, err := s.snapshot(ctx, tx, headID.Int64, false)
		if err != nil {
			return st, err
		}
		st.head = &h
	}

	var baseID sql.NullInt64
	err = tx.QueryRowContext(ctx,
		"SELECT snapshot_id FROM bases WHERE profile_id = ? AND line_id = ?", profileID, st.lineID).Scan(&baseID)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return st, err
	}
	if baseID.Valid {
		b, err := s.snapshot(ctx, tx, baseID.Int64, false)
		if err != nil {
			return st, err
		}
		st.base = &b
	}

	err = tx.QueryRowContext(ctx, `
		SELECT id FROM conflicts WHERE line_id = ? AND profile_id = ? AND resolved_at IS NULL`,
		st.lineID, profileID).Scan(&st.conflictID)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return st, err
	}
	return st, nil
}

func (s *Store) requireAccountBlobs(ctx context.Context, tx *sql.Tx, accountID int64, m manifest.Manifest) error {
	for _, e := range m.Entries() {
		var one int
		err := tx.QueryRowContext(ctx,
			"SELECT 1 FROM account_blobs WHERE account_id = ? AND hash = ?", accountID, e.SHA256).Scan(&one)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrMissingBlobs
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// settle records that the profile holds the head, and closes its conflict
// if it has one: the device got to the head's content on its own.
func (s *Store) settle(ctx context.Context, tx *sql.Tx, profileID int64, st state) error {
	if err := s.setBase(ctx, tx, profileID, st.lineID, st.head.ID); err != nil {
		return err
	}
	if st.conflictID != 0 {
		_, err := tx.ExecContext(ctx, `
			UPDATE conflicts SET resolved_at = ?, resolution = 'converged', result_id = ? WHERE id = ?`,
			s.unix(), st.head.ID, st.conflictID)
		return err
	}
	return nil
}

// branch makes snapshotID the tip of the profile's conflict on the line,
// opening the conflict if there isn't one, and the profile's base.
func (s *Store) branch(ctx context.Context, tx *sql.Tx, profileID int64, st state, snapshotID int64) error {
	var err error
	if st.conflictID != 0 {
		_, err = tx.ExecContext(ctx, "UPDATE conflicts SET branch_id = ? WHERE id = ?", snapshotID, st.conflictID)
	} else {
		_, err = tx.ExecContext(ctx, `
			INSERT INTO conflicts (line_id, profile_id, branch_id, opened_at)
			VALUES (?, ?, ?, ?)`, st.lineID, profileID, snapshotID, s.unix())
	}
	if err != nil {
		return err
	}
	return s.setBase(ctx, tx, profileID, st.lineID, snapshotID)
}

func (s *Store) setBase(ctx context.Context, tx *sql.Tx, profileID, lineID, snapshotID int64) error {
	_, err := tx.ExecContext(ctx, `
		INSERT INTO bases (profile_id, line_id, snapshot_id, updated_at) VALUES (?, ?, ?, ?)
		ON CONFLICT (profile_id, line_id) DO UPDATE SET
			snapshot_id = excluded.snapshot_id, updated_at = excluded.updated_at`,
		profileID, lineID, snapshotID, s.unix())
	return err
}

// lineForProfile checks that the profile's player owns the line.
func (s *Store) lineForProfile(ctx context.Context, tx *sql.Tx, profileID, lineID int64) (int64, error) {
	var playerID int64
	err := tx.QueryRowContext(ctx, `
		SELECT l.player_id FROM lines l JOIN profiles p ON p.player_id = l.player_id
		WHERE l.id = ? AND p.id = ?`, lineID, profileID).Scan(&playerID)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, ErrNotFound
	}
	return playerID, err
}

func (s *Store) insertSnapshot(ctx context.Context, tx *sql.Tx, lineID int64, req SyncRequest, origin string, parent, mergeParent *int64) (Snapshot, error) {
	var profile *int64
	if req.ProfileID != 0 {
		profile = &req.ProfileID
	}
	if len(req.GameVersion) > 64 {
		req.GameVersion = req.GameVersion[:64]
	}
	snap := Snapshot{
		LineID:        lineID,
		ContentHash:   req.Local.Hash(),
		TotalSize:     req.Local.TotalSize(),
		FileCount:     len(req.Local.Entries()),
		ParentID:      parent,
		MergeParentID: mergeParent,
		ProfileID:     profile,
		GameVersion:   req.GameVersion,
		Origin:        origin,
		CreatedAt:     time.Unix(s.unix(), 0),
		Manifest:      req.Local,
	}
	res, err := tx.ExecContext(ctx, `
		INSERT INTO snapshots (line_id, content_hash, manifest, total_size, file_count,
			parent_id, merge_parent_id, profile_id, game_version, origin, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		lineID, snap.ContentHash, req.Local.Canonical(), snap.TotalSize, snap.FileCount,
		parent, mergeParent, profile, snap.GameVersion, origin, snap.CreatedAt.Unix())
	if err != nil {
		return Snapshot{}, err
	}
	snap.ID, _ = res.LastInsertId()
	return snap, nil
}

type queryer interface {
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

const snapshotColumns = `
	s.id, s.line_id, s.content_hash, s.total_size, s.file_count, s.parent_id,
	s.merge_parent_id, s.profile_id, s.game_version, s.pinned, s.note, s.origin, s.created_at,
	COALESCE(p.label, ''), COALESCE(d.name, '')`

const snapshotJoins = `
	FROM snapshots s
	LEFT JOIN profiles p ON p.id = s.profile_id
	LEFT JOIN devices d ON d.id = p.device_id`

type scanner interface{ Scan(dest ...any) error }

func scanSnapshot(r scanner) (Snapshot, error) {
	var sn Snapshot
	var parent, merge, profile sql.NullInt64
	var created int64
	err := r.Scan(&sn.ID, &sn.LineID, &sn.ContentHash, &sn.TotalSize, &sn.FileCount, &parent,
		&merge, &profile, &sn.GameVersion, &sn.Pinned, &sn.Note, &sn.Origin, &created,
		&sn.ProfileLabel, &sn.DeviceName)
	sn.ParentID, sn.MergeParentID, sn.ProfileID = nullInt(parent), nullInt(merge), nullInt(profile)
	sn.CreatedAt = time.Unix(created, 0)
	return sn, err
}

func (s *Store) snapshot(ctx context.Context, q queryer, id int64, withManifest bool) (Snapshot, error) {
	sn, err := scanSnapshot(q.QueryRowContext(ctx, "SELECT "+snapshotColumns+snapshotJoins+" WHERE s.id = ?", id))
	if errors.Is(err, sql.ErrNoRows) {
		return Snapshot{}, ErrNotFound
	}
	if err != nil || !withManifest {
		return sn, err
	}
	var canonical []byte
	if err := q.QueryRowContext(ctx, "SELECT manifest FROM snapshots WHERE id = ?", id).Scan(&canonical); err != nil {
		return Snapshot{}, err
	}
	sn.Manifest, err = manifest.Parse(canonical)
	return sn, err
}

// Snapshot loads one of an account's snapshots with its manifest.
func (s *Store) Snapshot(ctx context.Context, accountID, id int64) (Snapshot, error) {
	if err := ownsSnapshot(ctx, s.db, accountID, id); err != nil {
		return Snapshot{}, err
	}
	return s.snapshot(ctx, s.db, id, true)
}

// ownsSnapshot returns ErrNotFound unless the snapshot is on one of the
// account's lines. Someone else's snapshot looks the same as a missing one.
func ownsSnapshot(ctx context.Context, q queryer, accountID, snapshotID int64) error {
	var one int
	err := q.QueryRowContext(ctx,
		"SELECT 1 FROM snapshots WHERE id = ? AND line_id IN ("+accountLines+")", snapshotID, accountID).Scan(&one)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	return err
}
