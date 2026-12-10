package store

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

func TestAccessTokens(t *testing.T) {
	s := open(t)
	ctx := context.Background()
	clock := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)
	s.SetClock(func() time.Time { return clock })
	ana, _ := account(t, s, "ana@example.com")
	leo, _ := account(t, s, "leo@example.com")

	for _, bad := range [][]string{nil, {"saves:delete"}, {ScopeSavesRead, "admin"}} {
		if _, _, err := s.CreateAccessToken(ctx, ana.ID, "backup", bad, nil); !errors.Is(err, ErrBadScopes) {
			t.Errorf("scopes %v: %v", bad, err)
		}
	}
	if _, _, err := s.CreateAccessToken(ctx, ana.ID, " ", []string{ScopeSavesRead}, nil); !errors.Is(err, ErrBadName) {
		t.Errorf("blank name: %v", err)
	}

	expires := clock.Add(24 * time.Hour)
	tok, secret, err := s.CreateAccessToken(ctx, ana.ID, "backup script",
		[]string{ScopeSavesWrite, ScopeSavesRead, ScopeSavesRead}, &expires)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(secret, "cxa_") || strings.Join(tok.Scopes, " ") != "saves:read saves:write" {
		t.Fatalf("token %+v, secret %q", tok, secret)
	}

	got, err := s.AccessTokenBySecret(ctx, secret)
	if err != nil || got.ID != tok.ID || got.AccountID != ana.ID || !got.Has(ScopeSavesWrite) || got.Has(ScopeDevicesRead) {
		t.Fatalf("lookup: %+v %v", got, err)
	}
	if list, _ := s.AccessTokens(ctx, ana.ID); len(list) != 1 || list[0].LastUsedAt == nil {
		t.Fatalf("ana's tokens: %+v", list)
	}
	for _, wrong := range []string{"", secret[:len(secret)-1], strings.TrimPrefix(secret, "cxa_")} {
		if _, err := s.AccessTokenBySecret(ctx, wrong); !errors.Is(err, ErrNotFound) {
			t.Errorf("%q: %v", wrong, err)
		}
	}

	// Leo can't see or delete it.
	if list, _ := s.AccessTokens(ctx, leo.ID); len(list) != 0 {
		t.Fatal("leo sees ana's token")
	}
	if err := s.DeleteAccessToken(ctx, leo.ID, tok.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("leo deletes ana's token: %v", err)
	}

	// Expired.
	clock = expires
	if _, err := s.AccessTokenBySecret(ctx, secret); !errors.Is(err, ErrNotFound) {
		t.Fatalf("expired token: %v", err)
	}

	// Deleted.
	_, other, _ := s.CreateAccessToken(ctx, ana.ID, "phone app", []string{ScopeDevicesRead}, nil)
	list, _ := s.AccessTokens(ctx, ana.ID)
	if err := s.DeleteAccessToken(ctx, ana.ID, list[0].ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.AccessTokenBySecret(ctx, other); !errors.Is(err, ErrNotFound) {
		t.Fatalf("deleted token: %v", err)
	}
}

func TestUploadWithBase(t *testing.T) {
	s := open(t)
	ctx := context.Background()
	ana, p := account(t, s, "ana@example.com")
	_, prof := pair(t, s, "switch", p)
	sw := client{t, s, prof}
	sw.commit(save(t, "a"))
	lines, _ := s.Lines(ctx, ana.ID)
	line, head := lines[0].ID, lines[0].Head.ID

	up := save(t, "from a script")
	if err := s.ClaimBlob(ctx, ana.ID, up.Entries()[0].SHA256, 1, 0); err != nil {
		t.Fatal(err)
	}
	stale := head - 1
	if _, _, err := s.Upload(ctx, ana.ID, line, up, OriginAPI, &stale); !errors.Is(err, ErrNotCurrent) {
		t.Fatalf("stale base: %v", err)
	}
	snap, changed, err := s.Upload(ctx, ana.ID, line, up, OriginAPI, &head)
	if err != nil || !changed || snap.Origin != OriginAPI || *snap.ParentID != head {
		t.Fatalf("upload: %+v %v %v", snap, changed, err)
	}
	// The old head is no longer current.
	if _, _, err := s.Upload(ctx, ana.ID, line, save(t, "again"), OriginAPI, &head); !errors.Is(err, ErrNotCurrent) {
		t.Fatalf("second upload from the old head: %v", err)
	}
}
