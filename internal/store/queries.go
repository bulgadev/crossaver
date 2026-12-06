package store

import (
	"context"
	"database/sql"
	"time"
)

// Line is a save history for one player and one game, with what the panel
// shows in a list.
type Line struct {
	ID            int64
	PlayerID      int64
	PlayerName    string
	GameID        string
	GameTitle     string
	Head          *Snapshot
	Snapshots     int
	OpenConflicts int
}

// DisplayTitle is the game's title, or its id when no client sent one.
func (l Line) DisplayTitle() string {
	if l.GameTitle != "" {
		return l.GameTitle
	}
	return l.GameID
}

const lineSelect = `
	SELECT l.id, l.player_id, pl.name, l.game_id, l.title, l.head_id,
		(SELECT COUNT(*) FROM snapshots s WHERE s.line_id = l.id),
		(SELECT COUNT(*) FROM conflicts c WHERE c.line_id = l.id AND c.resolved_at IS NULL)
	FROM lines l
	JOIN players pl ON pl.id = l.player_id`

// accountLines selects the ids of an account's lines; queries use it to
// keep one account from reaching another's data by guessing ids.
const accountLines = `
	SELECT l.id FROM lines l JOIN players pl ON pl.id = l.player_id WHERE pl.account_id = ?`

func (s *Store) scanLines(ctx context.Context, rows *sql.Rows) ([]Line, error) {
	defer rows.Close()
	var out []Line
	var heads []sql.NullInt64
	for rows.Next() {
		var l Line
		var head sql.NullInt64
		if err := rows.Scan(&l.ID, &l.PlayerID, &l.PlayerName, &l.GameID, &l.GameTitle, &head,
			&l.Snapshots, &l.OpenConflicts); err != nil {
			return nil, err
		}
		out = append(out, l)
		heads = append(heads, head)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	rows.Close() // free the single connection before the next queries
	for i, h := range heads {
		if !h.Valid {
			continue
		}
		sn, err := s.snapshot(ctx, s.db, h.Int64, false)
		if err != nil {
			return nil, err
		}
		out[i].Head = &sn
	}
	return out, nil
}

// Lines lists an account's lines, conflicts first, then most recently
// changed.
func (s *Store) Lines(ctx context.Context, accountID int64) ([]Line, error) {
	rows, err := s.db.QueryContext(ctx, lineSelect+`
		WHERE pl.account_id = ?
		ORDER BY 8 DESC, (SELECT created_at FROM snapshots WHERE id = l.head_id) DESC, l.id`, accountID)
	if err != nil {
		return nil, err
	}
	return s.scanLines(ctx, rows)
}

// LineByID loads one of an account's lines.
func (s *Store) LineByID(ctx context.Context, accountID, id int64) (Line, error) {
	rows, err := s.db.QueryContext(ctx, lineSelect+" WHERE l.id = ? AND pl.account_id = ?", id, accountID)
	if err != nil {
		return Line{}, err
	}
	lines, err := s.scanLines(ctx, rows)
	if err != nil {
		return Line{}, err
	}
	if len(lines) == 0 {
		return Line{}, ErrNotFound
	}
	return lines[0], nil
}

// History lists the snapshots of one of an account's lines, newest first.
func (s *Store) History(ctx context.Context, accountID, lineID int64) ([]Snapshot, error) {
	rows, err := s.db.QueryContext(ctx,
		"SELECT "+snapshotColumns+snapshotJoins+" WHERE s.line_id = ? AND s.line_id IN ("+accountLines+") ORDER BY s.id DESC",
		lineID, accountID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Snapshot
	for rows.Next() {
		sn, err := scanSnapshot(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, sn)
	}
	return out, rows.Err()
}

// Conflict is an open conflict, as the panel shows it.
type Conflict struct {
	ID           int64
	LineID       int64
	ProfileID    int64
	ProfileLabel string
	DeviceName   string
	Branch       Snapshot
	OpenedAt     time.Time
}

// OpenConflicts lists an account's unresolved conflicts on one line
// (lineID 0 = all its lines).
func (s *Store) OpenConflicts(ctx context.Context, accountID, lineID int64) ([]Conflict, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT c.id, c.line_id, c.profile_id, p.label, d.name, c.branch_id, c.opened_at
		FROM conflicts c
		JOIN profiles p ON p.id = c.profile_id
		JOIN devices d ON d.id = p.device_id
		WHERE c.resolved_at IS NULL AND (? = 0 OR c.line_id = ?) AND c.line_id IN (`+accountLines+`)
		ORDER BY c.opened_at`, lineID, lineID, accountID)
	if err != nil {
		return nil, err
	}
	var out []Conflict
	var branches []int64
	for rows.Next() {
		var c Conflict
		var branch, opened int64
		if err := rows.Scan(&c.ID, &c.LineID, &c.ProfileID, &c.ProfileLabel, &c.DeviceName, &branch, &opened); err != nil {
			rows.Close()
			return nil, err
		}
		c.OpenedAt = time.Unix(opened, 0)
		out = append(out, c)
		branches = append(branches, branch)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	rows.Close()
	for i, b := range branches {
		sn, err := s.snapshot(ctx, s.db, b, false)
		if err != nil {
			return nil, err
		}
		out[i].Branch = sn
	}
	return out, nil
}

// SetPinned pins or unpins one of an account's snapshots. Pinned
// snapshots are never pruned.
func (s *Store) SetPinned(ctx context.Context, accountID, snapshotID int64, pinned bool, note string) error {
	if len(note) > 200 {
		note = note[:200]
	}
	res, err := s.db.ExecContext(ctx,
		"UPDATE snapshots SET pinned = ?, note = ? WHERE id = ? AND line_id IN ("+accountLines+")",
		pinned, note, snapshotID, accountID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// LinesForProfile lists the lines of the player a profile is bound to.
func (s *Store) LinesForProfile(ctx context.Context, profileID int64) ([]Line, error) {
	rows, err := s.db.QueryContext(ctx, lineSelect+`
		WHERE l.player_id = (SELECT player_id FROM profiles WHERE id = ?) AND l.head_id IS NOT NULL
		ORDER BY l.game_id`, profileID)
	if err != nil {
		return nil, err
	}
	return s.scanLines(ctx, rows)
}
