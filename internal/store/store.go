// Package store is the server's database: accounts and their sessions,
// players, devices, profiles, save lines and their snapshots. File contents
// live in the blob store; this package stores only manifests, the graph
// between snapshots, and which account may read which blob.
package store

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	_ "embed"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"time"

	_ "modernc.org/sqlite"

	"github.com/bulgadev/crossaver/internal/manifest"
)

//go:embed schema.sql
var schemaV1 string

//go:embed migrate_v2.sql
var migrateV2 string

//go:embed migrate_v3.sql
var migrateV3 string

//go:embed migrate_v4.sql
var migrateV4 string

//go:embed migrate_v5.sql
var migrateV5 string

//go:embed migrate_v6.sql
var migrateV6 string

//go:embed migrate_v7.sql
var migrateV7 string

//go:embed migrate_v8.sql
var migrateV8 string

//go:embed migrate_v9.sql
var migrateV9 string

// schemaVersion is the version this code writes. Older databases are
// migrated one step at a time on open; a fresh database runs every step,
// so the migrations are tested on every test run.
const schemaVersion = 9

// ErrNotFound is returned when a looked-up row does not exist.
var ErrNotFound = errors.New("store: not found")

// Store wraps the SQLite database.
type Store struct {
	db  *sql.DB
	now func() time.Time
}

// Open opens or creates the database at path and brings the schema up to
// date. Use ":memory:" in tests.
func Open(path string) (*Store, error) {
	dsn := "file:" + path +
		"?_pragma=foreign_keys(1)" +
		"&_pragma=busy_timeout(5000)" +
		"&_pragma=journal_mode(WAL)" +
		"&_pragma=synchronous(NORMAL)" +
		"&_txlock=immediate"
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	// One connection: SQLite has one writer anyway, and this makes every
	// transaction serializable without retry loops. Transactions are short;
	// blob transfer happens outside them.
	db.SetMaxOpenConns(1)

	s := &Store{db: db, now: time.Now}
	if err := s.migrate(); err != nil {
		db.Close()
		return nil, err
	}
	return s, nil
}

// Close closes the database.
func (s *Store) Close() error { return s.db.Close() }

// SetClock replaces the time source. For tests.
func (s *Store) SetClock(now func() time.Time) { s.now = now }

func (s *Store) unix() int64 { return s.now().Unix() }

func (s *Store) migrate() error {
	var version int
	if err := s.db.QueryRow("PRAGMA user_version").Scan(&version); err != nil {
		return err
	}
	if version > schemaVersion {
		return fmt.Errorf("store: database schema version %d is newer than this server", version)
	}
	if version == schemaVersion {
		return nil
	}

	// Rebuilding a table means dropping it while others still point at
	// it, so foreign keys go off for the migration and are checked by hand
	// before each step commits. SQLite only changes this setting outside a
	// transaction.
	if _, err := s.db.Exec("PRAGMA foreign_keys = OFF"); err != nil {
		return err
	}
	defer s.db.Exec("PRAGMA foreign_keys = ON")

	ctx := context.Background()
	for version < schemaVersion {
		next := version + 1
		err := s.tx(ctx, func(tx *sql.Tx) error {
			var err error
			switch next {
			case 1:
				_, err = tx.ExecContext(ctx, schemaV1)
			case 2:
				if _, err = tx.ExecContext(ctx, migrateV2); err == nil {
					err = claimExistingBlobs(ctx, tx)
				}
			case 3:
				_, err = tx.ExecContext(ctx, migrateV3)
			case 4:
				_, err = tx.ExecContext(ctx, migrateV4)
			case 5:
				_, err = tx.ExecContext(ctx, migrateV5)
			case 6:
				_, err = tx.ExecContext(ctx, migrateV6)
			case 7:
				_, err = tx.ExecContext(ctx, migrateV7)
			case 8:
				_, err = tx.ExecContext(ctx, migrateV8)
			case 9:
				if _, err = tx.ExecContext(ctx, migrateV9); err == nil {
					err = sizeClaimedBlobs(ctx, tx)
				}
			}
			if err != nil {
				return fmt.Errorf("store: migrate to version %d: %w", next, err)
			}
			if err := foreignKeyCheck(ctx, tx); err != nil {
				return fmt.Errorf("store: migrate to version %d: %w", next, err)
			}
			_, err = tx.ExecContext(ctx, fmt.Sprintf("PRAGMA user_version = %d", next))
			return err
		})
		if err != nil {
			return err
		}
		version = next
	}
	return nil
}

func foreignKeyCheck(ctx context.Context, tx *sql.Tx) error {
	rows, err := tx.QueryContext(ctx, "PRAGMA foreign_key_check")
	if err != nil {
		return err
	}
	defer rows.Close()
	if rows.Next() {
		var table string
		var rowid sql.NullInt64
		var parent string
		var fk int
		if err := rows.Scan(&table, &rowid, &parent, &fk); err != nil {
			return err
		}
		return fmt.Errorf("foreign key violation: %s row %d points at a missing %s", table, rowid.Int64, parent)
	}
	return rows.Err()
}

// claimExistingBlobs gives each account the blobs its snapshots already
// use. Before version 2 there was one owner, so every stored blob was
// theirs.
func claimExistingBlobs(ctx context.Context, tx *sql.Tx) error {
	rows, err := tx.QueryContext(ctx, `
		SELECT pl.account_id, s.manifest
		FROM snapshots s
		JOIN lines l ON l.id = s.line_id
		JOIN players pl ON pl.id = l.player_id`)
	if err != nil {
		return err
	}
	type claim struct {
		account int64
		hash    string
	}
	var claims []claim
	for rows.Next() {
		var account int64
		var canonical []byte
		if err := rows.Scan(&account, &canonical); err != nil {
			rows.Close()
			return err
		}
		m, err := manifest.Parse(canonical)
		if err != nil {
			rows.Close()
			return err
		}
		for _, e := range m.Entries() {
			claims = append(claims, claim{account, e.SHA256})
		}
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return err
	}
	rows.Close()
	for _, c := range claims {
		if _, err := tx.ExecContext(ctx,
			"INSERT OR IGNORE INTO account_blobs (account_id, hash) VALUES (?, ?)", c.account, c.hash); err != nil {
			return err
		}
	}
	return nil
}

// sizeClaimedBlobs fills in the size of every claimed blob a snapshot or
// RetroArch file uses. A claim nothing uses stays at 0 and is pruned.
func sizeClaimedBlobs(ctx context.Context, tx *sql.Tx) error {
	sizes, err := usedBlobs(ctx, tx)
	if err != nil {
		return err
	}
	for hash, size := range sizes {
		if _, err := tx.ExecContext(ctx, "UPDATE account_blobs SET size = ? WHERE hash = ?", size, hash); err != nil {
			return err
		}
	}
	return nil
}

// tx runs fn in a write transaction (BEGIN IMMEDIATE, via the DSN).
func (s *Store) tx(ctx context.Context, fn func(*sql.Tx) error) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := fn(tx); err != nil {
		return err
	}
	return tx.Commit()
}

// newSecret returns 32 random bytes as unpadded base64url.
func newSecret() string {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		panic(err) // crypto/rand does not fail on supported platforms
	}
	return base64.RawURLEncoding.EncodeToString(b)
}

// hashSecret is how tokens are stored. Tokens are 256-bit random values, so
// a plain SHA-256 is enough; a slow password hash would add nothing.
func hashSecret(secret string) string {
	sum := sha256.Sum256([]byte(secret))
	return hex.EncodeToString(sum[:])
}

func nullInt(v sql.NullInt64) *int64 {
	if !v.Valid {
		return nil
	}
	return &v.Int64
}
