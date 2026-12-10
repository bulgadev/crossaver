package store

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/bulgadev/crossaver/internal/manifest"
)

func TestStorageQuota(t *testing.T) {
	s := open(t)
	ctx := context.Background()
	ana, _ := account(t, s, "ana@example.com")
	const quota = 10

	if err := s.ClaimBlob(ctx, ana.ID, sha("a"), 6, quota); err != nil {
		t.Fatal(err)
	}
	// A blob the account already has costs nothing more.
	if err := s.ClaimBlob(ctx, ana.ID, sha("a"), 6, quota); err != nil {
		t.Fatalf("claiming an owned blob again: %v", err)
	}
	if err := s.ClaimBlob(ctx, ana.ID, sha("b"), 5, quota); !errors.Is(err, ErrQuotaExceeded) {
		t.Fatalf("6 + 5 bytes under a quota of 10: %v", err)
	}
	if ok, _ := s.OwnsBlob(ctx, ana.ID, sha("b")); ok {
		t.Fatal("a refused blob was claimed")
	}
	// Several at once go in together or not at all.
	if err := s.ClaimBlobs(ctx, ana.ID, quota,
		manifest.Entry{SHA256: sha("c"), Size: 2}, manifest.Entry{SHA256: sha("d"), Size: 3}); !errors.Is(err, ErrQuotaExceeded) {
		t.Fatalf("claiming 5 more: %v", err)
	}
	if ok, _ := s.OwnsBlob(ctx, ana.ID, sha("c")); ok {
		t.Fatal("part of a refused claim stuck")
	}
	if err := s.ClaimBlobs(ctx, ana.ID, quota,
		manifest.Entry{SHA256: sha("c"), Size: 2}, manifest.Entry{SHA256: sha("d"), Size: 2}); err != nil {
		t.Fatal(err)
	}
	if used, err := s.StorageUsed(ctx, ana.ID); err != nil || used != 10 {
		t.Fatalf("used = %d, %v; want 10", used, err)
	}
	// Another account has its own quota, even for the same blob.
	leo, _ := account(t, s, "leo@example.com")
	if err := s.ClaimBlob(ctx, leo.ID, sha("a"), 6, quota); err != nil {
		t.Fatal(err)
	}
	// 0 is no limit.
	if err := s.ClaimBlob(ctx, ana.ID, sha("e"), 1<<40, 0); err != nil {
		t.Fatal(err)
	}
}

func TestWebDAVFileLimit(t *testing.T) {
	s := open(t)
	ctx := context.Background()
	_, pl := account(t, s, "ana@example.com")
	if _, err := s.db.Exec(`
		WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i + 1 FROM n WHERE i < ?)
		INSERT INTO webdav_files (player_id, path, sha256, md5, size, updated_at)
		SELECT ?, 'states/' || i, ?, '', 0, 0 FROM n`, maxWebDAVFiles, pl.ID, sha("")); err != nil {
		t.Fatal(err)
	}
	if err := s.UpsertWebDAVFile(ctx, pl.ID, "states/new", sha(""), "", 0); !errors.Is(err, ErrQuotaExceeded) {
		t.Fatalf("a file past the limit: %v", err)
	}
	if err := s.UpsertWebDAVFile(ctx, pl.ID, "states/1", sha("x"), "", 1); err != nil {
		t.Fatalf("replacing a file at the limit: %v", err)
	}
}

func TestPrune(t *testing.T) {
	s := open(t)
	ctx := context.Background()
	now := time.Unix(1_800_000_000, 0)
	s.SetClock(func() time.Time { return now })
	ana, pl := account(t, s, "ana@example.com")
	_, prof := pair(t, s, "Switch", pl)
	(client{t, s, prof}).commit(save(t, "in a snapshot"))
	inSnapshot := save(t, "in a snapshot").Entries()[0].SHA256
	for _, h := range []string{inSnapshot, sha("in a file"), sha("orphan")} {
		if err := s.ClaimBlob(ctx, ana.ID, h, 1, 0); err != nil {
			t.Fatal(err)
		}
		if err := s.SetBlobMD5(ctx, h, "md5"); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.UpsertWebDAVFile(ctx, pl.ID, "states/a", sha("in a file"), "md5", 1); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.CreateSession(ctx, ana.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.StartLogin(ctx, "ana@example.com"); err != nil {
		t.Fatal(err)
	}
	expired := now.Add(time.Hour)
	if _, _, err := s.CreateAccessToken(ctx, ana.ID, "script", []string{ScopeSavesRead}, &expired); err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := s.StartPairing(ctx, "Wii U", "wiiu"); err != nil {
		t.Fatal(err)
	}

	// Later, a fresh upload is waiting for its commit, and the rest has
	// expired.
	now = now.Add(SessionTTL + time.Hour)
	if err := s.ClaimBlob(ctx, ana.ID, sha("uploading"), 1, 0); err != nil {
		t.Fatal(err)
	}
	keep, err := s.Prune(ctx, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]bool{inSnapshot: true, sha("in a file"): true, sha("uploading"): true}
	if fmt.Sprint(keep) != fmt.Sprint(want) {
		t.Fatalf("keep = %v, want %v", keep, want)
	}
	if ok, _ := s.OwnsBlob(ctx, ana.ID, sha("orphan")); ok {
		t.Fatal("an old unused claim survived")
	}
	if _, err := s.BlobMD5(ctx, sha("orphan")); !errors.Is(err, ErrNotFound) {
		t.Fatalf("md5 of an unused blob: %v", err)
	}
	if _, err := s.BlobMD5(ctx, inSnapshot); err != nil {
		t.Fatalf("md5 of a used blob: %v", err)
	}
	for table, want := range map[string]int{"sessions": 0, "login_tokens": 0, "pairings": 0, "access_tokens": 1} {
		var n int
		if err := s.db.QueryRow("SELECT COUNT(*) FROM " + table).Scan(&n); err != nil || n != want {
			t.Errorf("%s: %d rows, %v; want %d", table, n, err, want)
		}
	}
}

func TestPairingsArePrunedAndCapped(t *testing.T) {
	s := open(t)
	ctx := context.Background()
	now := time.Unix(1_800_000_000, 0)
	s.SetClock(func() time.Time { return now })
	if _, _, _, err := s.StartPairing(ctx, "Old", "switch"); err != nil {
		t.Fatal(err)
	}
	now = now.Add(PairingTTL)
	if _, _, _, err := s.StartPairing(ctx, "New", "switch"); err != nil {
		t.Fatal(err)
	}
	var names string
	s.db.QueryRow("SELECT group_concat(name) FROM pairings").Scan(&names)
	if names != "New" {
		t.Fatalf("pairings after the first expired: %q", names)
	}

	if _, err := s.db.Exec(`
		WITH RECURSIVE n(i) AS (SELECT 2 UNION ALL SELECT i + 1 FROM n WHERE i < ?)
		INSERT INTO pairings (code, poll_hash, name, kind, created_at, expires_at)
		SELECT 'C' || i, 'P' || i, 'Flood', 'switch', ?, ?2 + 600 FROM n`,
		maxPendingPairings, now.Unix()); err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := s.StartPairing(ctx, "One too many", "switch"); !errors.Is(err, ErrRateLimited) {
		t.Fatalf("pairing past the cap: %v", err)
	}
	now = now.Add(PairingTTL)
	if _, _, _, err := s.StartPairing(ctx, "After they expire", "switch"); err != nil {
		t.Fatal(err)
	}
}
