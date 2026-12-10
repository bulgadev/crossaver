package store

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/bulgadev/crossaver/internal/syncrule"
)

// Nothing of one account is reachable through another's ids.
func TestAccountsAreIsolated(t *testing.T) {
	s := open(t)
	ctx := context.Background()
	ana, anaPlayer := account(t, s, "ana@example.com")
	leo, leoPlayer := account(t, s, "leo@example.com")
	anaDev, anaProf := pair(t, s, "switch", anaPlayer)
	c := client{t, s, anaProf}
	snap := c.commit(save(t, "ana's progress")).Snapshot

	if lines, _ := s.Lines(ctx, leo.ID); len(lines) != 0 {
		t.Fatalf("leo sees %d lines", len(lines))
	}
	if _, err := s.LineByID(ctx, leo.ID, snap.LineID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("leo loads ana's line: %v", err)
	}
	if h, _ := s.History(ctx, leo.ID, snap.LineID); len(h) != 0 {
		t.Fatal("leo reads ana's history")
	}
	if _, err := s.Snapshot(ctx, leo.ID, snap.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("leo loads ana's snapshot: %v", err)
	}
	if _, err := s.Restore(ctx, leo.ID, snap.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("leo restores ana's snapshot: %v", err)
	}
	if err := s.SetPinned(ctx, leo.ID, snap.ID, true, ""); !errors.Is(err, ErrNotFound) {
		t.Fatalf("leo pins ana's snapshot: %v", err)
	}
	if err := s.RevokeDevice(ctx, leo.ID, anaDev.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("leo revokes ana's device: %v", err)
	}
	if p, _ := s.Profiles(ctx, leo.ID, 0); len(p) != 0 {
		t.Fatal("leo sees ana's profiles")
	}
	// Binding across accounts, in both directions.
	if err := s.BindProfile(ctx, leo.ID, anaProf.ID, &leoPlayer.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("leo binds ana's profile: %v", err)
	}
	if err := s.BindProfile(ctx, ana.ID, anaProf.ID, &leoPlayer.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("ana binds her profile to leo's player: %v", err)
	}
	if lines, _ := s.Lines(ctx, ana.ID); len(lines) != 1 {
		t.Fatalf("ana sees %d lines, want 1", len(lines))
	}
}

func TestConflictsAreIsolated(t *testing.T) {
	s := open(t)
	ctx := context.Background()
	ana, p := account(t, s, "ana@example.com")
	leo, _ := account(t, s, "leo@example.com")
	_, p1 := pair(t, s, "switch", p)
	_, p2 := pair(t, s, "pc", p)
	sw, pc := client{t, s, p1}, client{t, s, p2}
	sw.commit(save(t, "a"))
	if got := pc.commit(save(t, "b")).Action; got != syncrule.Conflict {
		t.Fatalf("got %s, want conflict", got)
	}
	conflicts, _ := s.OpenConflicts(ctx, ana.ID, 0)
	if len(conflicts) != 1 {
		t.Fatalf("ana has %d conflicts", len(conflicts))
	}
	if c, _ := s.OpenConflicts(ctx, leo.ID, 0); len(c) != 0 {
		t.Fatal("leo sees ana's conflict")
	}
	if _, err := s.ResolveConflict(ctx, leo.ID, conflicts[0].ID, true); !errors.Is(err, ErrNotFound) {
		t.Fatalf("leo resolves ana's conflict: %v", err)
	}
}

func TestBlobsBelongToWhoeverUploadedThem(t *testing.T) {
	s := open(t)
	ctx := context.Background()
	ana, _ := account(t, s, "ana@example.com")
	leo, _ := account(t, s, "leo@example.com")
	h := save(t, "x").Entries()[0].SHA256
	if err := s.ClaimBlob(ctx, ana.ID, h, 1, 0); err != nil {
		t.Fatal(err)
	}
	if ok, _ := s.OwnsBlob(ctx, ana.ID, h); !ok {
		t.Fatal("ana doesn't own her blob")
	}
	if ok, _ := s.OwnsBlob(ctx, leo.ID, h); ok {
		t.Fatal("leo owns ana's blob")
	}
	missing, _ := s.MissingBlobs(ctx, leo.ID, []string{h, h})
	if len(missing) != 1 {
		t.Fatalf("leo's missing list: %v", missing)
	}
}

func TestPairingGoesToTheApprovingAccount(t *testing.T) {
	s := open(t)
	ctx := context.Background()
	leo, _ := account(t, s, "leo@example.com")
	code, poll, _, _ := s.StartPairing(ctx, "Leo's Switch", "switch")
	if p, err := s.PairingByCode(ctx, code); err != nil || p.Name != "Leo's Switch" {
		t.Fatalf("pairing by code: %+v, %v", p, err)
	}
	if err := s.ApprovePairing(ctx, leo.ID, code); err != nil {
		t.Fatal(err)
	}
	if _, err := s.PairingByCode(ctx, code); !errors.Is(err, ErrNotFound) {
		t.Fatalf("an approved code still shows as pending: %v", err)
	}
	dev, token, err := s.PollPairing(ctx, poll)
	if err != nil {
		t.Fatal(err)
	}
	got, _ := s.DeviceByToken(ctx, token)
	if dev.AccountID != leo.ID || got.AccountID != leo.ID {
		t.Fatalf("device in account %d/%d, want %d", dev.AccountID, got.AccountID, leo.ID)
	}
}

func TestSetupOnAFreshServer(t *testing.T) {
	s := open(t)
	ctx := context.Background()
	if need, _ := s.NeedsSetup(ctx); !need {
		t.Fatal("a fresh server should need setup")
	}
	code, err := s.NewSetupCode(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if s.CheckSetupCode(ctx, "AAAA-AAAA") || !s.CheckSetupCode(ctx, " "+code[:4]+code[5:]) {
		t.Fatal("setup code check is wrong")
	}
	owner, err := s.ClaimOwner(ctx, " Owner@Example.com ")
	if err != nil {
		t.Fatal(err)
	}
	if !owner.Owner || owner.Email != "owner@example.com" {
		t.Fatalf("owner = %+v", owner)
	}
	if players, _ := s.Players(ctx, owner.ID); len(players) != 1 || players[0].Name != "owner" {
		t.Fatalf("owner's players: %+v", players)
	}
	if need, _ := s.NeedsSetup(ctx); need {
		t.Fatal("still needs setup after claiming")
	}
	if s.CheckSetupCode(ctx, code) {
		t.Fatal("the setup code works after setup")
	}
	if _, err := s.ClaimOwner(ctx, "someone@example.com"); !errors.Is(err, ErrSetupDone) {
		t.Fatalf("a second claim: %v", err)
	}
}

func TestEmailIsUnique(t *testing.T) {
	s := open(t)
	ctx := context.Background()
	account(t, s, "ana@example.com")
	if _, err := s.CreateAccount(ctx, "ANA@example.com"); !errors.Is(err, ErrEmailTaken) {
		t.Fatalf("err = %v", err)
	}
	for _, bad := range []string{"", "ana", "ana@", "@x.com", "a b@x.com", "a@b@c.com", "a@localhost"} {
		if _, err := NormalizeEmail(bad); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
}

func TestSessions(t *testing.T) {
	s := open(t)
	ctx := context.Background()
	now := time.Unix(1_800_000_000, 0)
	s.SetClock(func() time.Time { return now })
	ana, _ := account(t, s, "ana@example.com")
	token, _, err := s.CreateSession(ctx, ana.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := s.SessionAccount(ctx, token); err != nil || got.ID != ana.ID {
		t.Fatalf("session: %+v, %v", got, err)
	}
	if _, err := s.SessionAccount(ctx, "not-a-token"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("bad token: %v", err)
	}
	s.DeleteSession(ctx, token)
	if _, err := s.SessionAccount(ctx, token); !errors.Is(err, ErrNotFound) {
		t.Fatalf("after logout: %v", err)
	}
	token, _, _ = s.CreateSession(ctx, ana.ID)
	now = now.Add(SessionTTL + time.Second)
	if _, err := s.SessionAccount(ctx, token); !errors.Is(err, ErrNotFound) {
		t.Fatalf("expired session: %v", err)
	}
}

func TestLoginByLinkWorksOnce(t *testing.T) {
	s := open(t)
	ctx := context.Background()
	l, err := s.StartLogin(ctx, "Ana@example.com")
	if err != nil {
		t.Fatal(err)
	}
	email, err := s.FinishLoginLink(ctx, l.Link)
	if err != nil || email != "ana@example.com" {
		t.Fatalf("link: %q, %v", email, err)
	}
	if _, err := s.FinishLoginLink(ctx, l.Link); !errors.Is(err, ErrNotFound) {
		t.Fatalf("link used twice: %v", err)
	}
	if _, err := s.FinishLoginCode(ctx, l.Browser, l.Code); !errors.Is(err, ErrNotFound) {
		t.Fatalf("code after the link was used: %v", err)
	}
}

func TestLoginByCode(t *testing.T) {
	s := open(t)
	ctx := context.Background()
	l, _ := s.StartLogin(ctx, "ana@example.com")
	other, _ := s.StartLogin(ctx, "ana@example.com")
	// The code only works with the cookie of the browser that asked.
	if _, err := s.FinishLoginCode(ctx, other.Browser, l.Code); err == nil && other.Code != l.Code {
		t.Fatal("a code worked in another browser's sign-in")
	}
	email, err := s.FinishLoginCode(ctx, l.Browser, l.Code[:3]+" "+l.Code[3:])
	if err != nil || email != "ana@example.com" {
		t.Fatalf("code: %q, %v", email, err)
	}
}

func TestWrongCodesEndTheLogin(t *testing.T) {
	s := open(t)
	ctx := context.Background()
	l, _ := s.StartLogin(ctx, "ana@example.com")
	wrong := "000000"
	if l.Code == wrong {
		wrong = "000001"
	}
	for i := 0; i < codeAttempts; i++ {
		if _, err := s.FinishLoginCode(ctx, l.Browser, wrong); !errors.Is(err, ErrWrongCode) {
			t.Fatalf("attempt %d: %v", i, err)
		}
	}
	if _, err := s.FinishLoginCode(ctx, l.Browser, l.Code); !errors.Is(err, ErrNotFound) {
		t.Fatalf("right code after too many wrong ones: %v", err)
	}
	if _, err := s.FinishLoginLink(ctx, l.Link); !errors.Is(err, ErrNotFound) {
		t.Fatalf("link after too many wrong codes: %v", err)
	}
}

func TestLoginExpiresAndIsRateLimited(t *testing.T) {
	s := open(t)
	ctx := context.Background()
	now := time.Unix(1_800_000_000, 0)
	s.SetClock(func() time.Time { return now })
	l, _ := s.StartLogin(ctx, "ana@example.com")
	now = now.Add(LoginTTL + time.Second)
	if _, err := s.FinishLoginLink(ctx, l.Link); !errors.Is(err, ErrNotFound) {
		t.Fatalf("expired link: %v", err)
	}
	for i := 1; i < loginsPerHour; i++ {
		if _, err := s.StartLogin(ctx, "ana@example.com"); err != nil {
			t.Fatalf("login %d: %v", i, err)
		}
	}
	if _, err := s.StartLogin(ctx, "ana@example.com"); !errors.Is(err, ErrRateLimited) {
		t.Fatalf("login over the limit: %v", err)
	}
	if _, err := s.StartLogin(ctx, "leo@example.com"); err != nil {
		t.Fatalf("another address is limited too: %v", err)
	}
	now = now.Add(time.Hour)
	if _, err := s.StartLogin(ctx, "ana@example.com"); err != nil {
		t.Fatalf("an hour later: %v", err)
	}
}

// A server that ran schema version 1 comes up with all of its data in one
// owner account, waiting for setup to give that account an email.
func TestMigrateFromVersion1(t *testing.T) {
	path := filepath.Join(t.TempDir(), "v1.db")
	db, err := sql.Open("sqlite", "file:"+path+"?_pragma=foreign_keys(1)")
	if err != nil {
		t.Fatal(err)
	}
	m := save(t, "old progress")
	hash := m.Entries()[0].SHA256
	for _, q := range []string{
		schemaV1,
		"PRAGMA user_version = 1",
		"INSERT INTO players (id, name, created_at) VALUES (1, 'me', 1)",
		fmt.Sprintf("INSERT INTO devices (id, name, kind, token_hash, created_at) VALUES (1, 'Switch', 'switch', '%s', 1)", hashSecret("cxd_old")),
		"INSERT INTO profiles (id, device_id, local_id, label, player_id, first_seen_at) VALUES (1, 1, 'u', 'U', 1, 1)",
		"INSERT INTO games (id, title) VALUES ('" + game + "', 'Pikmin 4')",
		"INSERT INTO lines (id, player_id, game_id) VALUES (1, 1, '" + game + "')",
		fmt.Sprintf("INSERT INTO snapshots (id, line_id, content_hash, manifest, total_size, file_count, profile_id, created_at) VALUES (1, 1, '%s', X'%x', 12, 1, 1, 1)", m.Hash(), m.Canonical()),
		"UPDATE lines SET head_id = 1",
		"INSERT INTO bases (profile_id, line_id, snapshot_id, updated_at) VALUES (1, 1, 1, 1)",
		"INSERT INTO settings (key, value) VALUES ('admin_token_hash', 'x')",
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	db.Close()

	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	ctx := context.Background()
	if need, _ := s.NeedsSetup(ctx); !need {
		t.Fatal("an upgraded server should need setup")
	}
	owner, err := s.ClaimOwner(ctx, "me@example.com")
	if err != nil || owner.ID != 1 {
		t.Fatalf("claim: %+v, %v", owner, err)
	}
	if players, _ := s.Players(ctx, 1); len(players) != 1 || players[0].Name != "me" {
		t.Fatalf("the upgraded account's players: %+v", players)
	}
	dev, err := s.DeviceByToken(ctx, "cxd_old")
	if err != nil || dev.AccountID != 1 {
		t.Fatalf("old device token: %+v, %v", dev, err)
	}
	lines, _ := s.Lines(ctx, 1)
	if len(lines) != 1 || lines[0].GameTitle != "Pikmin 4" || lines[0].Head == nil {
		t.Fatalf("lines after migration: %+v", lines)
	}
	if ok, _ := s.OwnsBlob(ctx, 1, hash); !ok {
		t.Fatal("the owner lost access to their blob")
	}
	if used, err := s.StorageUsed(ctx, 1); err != nil || used != m.TotalSize() {
		t.Fatalf("storage used after migration = %d, %v; want %d", used, err, m.TotalSize())
	}
	// And syncing still works from where the device was.
	c := client{t, s, Profile{ID: 1}}
	if got := c.plan(m).Action; got != syncrule.None {
		t.Fatalf("device in sync before the upgrade: %s", got)
	}
}

func TestPasskeys(t *testing.T) {
	s := open(t)
	ctx := context.Background()
	ana, _ := account(t, s, "ana@example.com")
	ben, _ := account(t, s, "ben@example.com")

	h1, err := s.UserHandle(ctx, ana.ID)
	if err != nil || len(h1) != 32 {
		t.Fatalf("handle %x, %v", h1, err)
	}
	if h2, _ := s.UserHandle(ctx, ana.ID); !bytes.Equal(h1, h2) {
		t.Fatal("the user handle changed")
	}
	if hb, _ := s.UserHandle(ctx, ben.ID); bytes.Equal(h1, hb) {
		t.Fatal("two accounts share a user handle")
	}
	if a, err := s.AccountByUserHandle(ctx, h1); err != nil || a.ID != ana.ID {
		t.Fatalf("by handle: %v, %v", a, err)
	}
	if _, err := s.AccountByUserHandle(ctx, nil); !errors.Is(err, ErrNotFound) {
		t.Fatalf("empty handle: %v", err)
	}

	if err := s.AddPasskey(ctx, ana.ID, []byte("k1"), "Mac", []byte(`{"v":1}`)); err != nil {
		t.Fatal(err)
	}
	if err := s.AddPasskey(ctx, ben.ID, []byte("k1"), "Mac", []byte(`{}`)); !errors.Is(err, ErrPasskeyExists) {
		t.Fatalf("same credential id twice: %v", err)
	}
	k, err := s.PasskeyByID(ctx, []byte("k1"))
	if err != nil || k.AccountID != ana.ID || k.LastUsedAt != nil {
		t.Fatalf("by id: %+v, %v", k, err)
	}
	if err := s.UsePasskey(ctx, []byte("k1"), []byte(`{"v":2}`)); err != nil {
		t.Fatal(err)
	}
	keys, _ := s.Passkeys(ctx, ana.ID)
	if len(keys) != 1 || string(keys[0].Credential) != `{"v":2}` || keys[0].LastUsedAt == nil {
		t.Fatalf("after use: %+v", keys)
	}
	if keys, _ := s.Passkeys(ctx, ben.ID); len(keys) != 0 {
		t.Fatalf("ben sees %v", keys)
	}
	if err := s.RemovePasskey(ctx, ben.ID, []byte("k1")); !errors.Is(err, ErrNotFound) {
		t.Fatalf("ben removed ana's passkey: %v", err)
	}
	if err := s.RemovePasskey(ctx, ana.ID, []byte("k1")); err != nil {
		t.Fatal(err)
	}
	if _, err := s.PasskeyByID(ctx, []byte("k1")); !errors.Is(err, ErrNotFound) {
		t.Fatalf("after removal: %v", err)
	}
}

func TestSignInWithIdentity(t *testing.T) {
	s := open(t)
	ctx := context.Background()
	ana, _ := account(t, s, "ana@example.com")

	// Closed: a stranger gets nothing, and no account appears.
	if _, err := s.SignInWithIdentity(ctx, "google", "g-1", "zoe@example.com", false); !errors.Is(err, ErrNotFound) {
		t.Fatalf("stranger, closed: %v", err)
	}
	if _, err := s.AccountByEmail(ctx, "zoe@example.com"); !errors.Is(err, ErrNotFound) {
		t.Fatal("an account was made with registration closed")
	}

	// A matching email links the identity to the existing account.
	a, err := s.SignInWithIdentity(ctx, "google", "g-2", "Ana@Example.com", false)
	if err != nil || a.ID != ana.ID {
		t.Fatalf("matching email: %v, %v", a, err)
	}
	// Later, the provider's user id decides, even after the address changed.
	a, err = s.SignInWithIdentity(ctx, "google", "g-2", "ana.new@example.com", false)
	if err != nil || a.ID != ana.ID {
		t.Fatalf("changed email: %v, %v", a, err)
	}
	ids, _ := s.Identities(ctx, ana.ID)
	if len(ids) != 1 || ids[0].Provider != "google" || ids[0].Email != "ana@example.com" || ids[0].LastUsedAt == nil {
		t.Fatalf("identities: %+v", ids)
	}

	// The same subject at another provider is another identity.
	if _, err := s.SignInWithIdentity(ctx, "github", "g-2", "zoe@example.com", false); !errors.Is(err, ErrNotFound) {
		t.Fatalf("subject reused across providers: %v", err)
	}

	// Open: a stranger gets an account with a player.
	z, err := s.SignInWithIdentity(ctx, "github", "1234", "zoe@example.com", true)
	if err != nil || z.Email != "zoe@example.com" || z.Owner {
		t.Fatalf("stranger, open: %v, %v", z, err)
	}
	if players, _ := s.Players(ctx, z.ID); len(players) != 1 {
		t.Fatalf("new account's players: %v", players)
	}
}

func TestUploadsStayInTheirAccount(t *testing.T) {
	s := open(t)
	ctx := context.Background()
	ana, p := account(t, s, "ana@example.com")
	leo, _ := account(t, s, "leo@example.com")
	_, prof := pair(t, s, "switch", p)
	sw := client{t, s, prof}
	sw.commit(save(t, "a"))
	lines, _ := s.Lines(ctx, ana.ID)
	line := lines[0].ID

	up := save(t, "uploaded")
	if _, _, err := s.Upload(ctx, ana.ID, line, up, OriginUpload, nil); err == nil {
		t.Fatal("upload with a blob ana doesn't have")
	}
	// Leo has the blob, but it's ana's game.
	if err := s.ClaimBlob(ctx, leo.ID, up.Entries()[0].SHA256, 1, 0); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.Upload(ctx, leo.ID, line, up, OriginUpload, nil); !errors.Is(err, ErrNotFound) {
		t.Fatalf("leo uploads to ana's game: %v", err)
	}

	if err := s.ClaimBlob(ctx, ana.ID, up.Entries()[0].SHA256, 1, 0); err != nil {
		t.Fatal(err)
	}
	snap, changed, err := s.Upload(ctx, ana.ID, line, up, OriginUpload, nil)
	if err != nil || !changed || snap.Origin != OriginUpload || snap.ProfileID != nil {
		t.Fatalf("upload: %+v %v %v", snap, changed, err)
	}
	if _, changed, _ := s.Upload(ctx, ana.ID, line, up, OriginUpload, nil); changed {
		t.Fatal("the same upload again made a version")
	}
	l, _ := s.LineByID(ctx, ana.ID, line)
	if l.Head == nil || l.Head.ID != snap.ID {
		t.Fatalf("head is %+v, want %d", l.Head, snap.ID)
	}
}

func TestRenameDevice(t *testing.T) {
	s := open(t)
	ctx := context.Background()
	ana, p := account(t, s, "ana@example.com")
	leo, _ := account(t, s, "leo@example.com")
	d, _ := pair(t, s, "switch", p)

	if err := s.RenameDevice(ctx, leo.ID, d.ID, "Mine now"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("leo renames ana's device: %v", err)
	}
	for _, bad := range []string{"", "   ", strings.Repeat("x", 65), "two\nlines"} {
		if err := s.RenameDevice(ctx, ana.ID, d.ID, bad); !errors.Is(err, ErrBadName) {
			t.Errorf("%q: %v", bad, err)
		}
	}
	if err := s.RenameDevice(ctx, ana.ID, d.ID, "  Living room Switch "); err != nil {
		t.Fatal(err)
	}
	devices, _ := s.Devices(ctx, ana.ID)
	if devices[0].Name != "Living room Switch" {
		t.Fatalf("name is %q", devices[0].Name)
	}
	if err := s.RevokeDevice(ctx, ana.ID, d.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.RenameDevice(ctx, ana.ID, d.ID, "Old"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("renaming an unlinked device: %v", err)
	}
}

func TestPasswords(t *testing.T) {
	s := open(t)
	ctx := context.Background()

	if err := ValidatePassword("1234567"); !errors.Is(err, ErrPasswordTooShort) {
		t.Fatalf("7 chars: %v", err)
	}
	if err := ValidatePassword(strings.Repeat("a", MaxPasswordBytes+1)); !errors.Is(err, ErrPasswordTooLong) {
		t.Fatalf("too long: %v", err)
	}
	if err := ValidatePassword("correct horse"); err != nil {
		t.Fatalf("valid passphrase: %v", err)
	}

	owner, err := s.ClaimOwnerWithPassword(ctx, "owner@example.com", "my-secret-pass")
	if err != nil || !owner.HasPassword {
		t.Fatalf("claim with password: %+v, %v", owner, err)
	}
	if _, err := s.AuthenticatePassword(ctx, "owner@example.com", "wrong-pass"); !errors.Is(err, ErrInvalidCredentials) {
		t.Fatalf("wrong password: %v", err)
	}
	if _, err := s.AuthenticatePassword(ctx, "nobody@example.com", "my-secret-pass"); !errors.Is(err, ErrInvalidCredentials) {
		t.Fatalf("unknown email: %v", err)
	}
	got, err := s.AuthenticatePassword(ctx, "OWNER@example.com", "my-secret-pass")
	if err != nil || got.ID != owner.ID || !got.HasPassword {
		t.Fatalf("authenticate: %+v, %v", got, err)
	}

	// Token purposes are strictly isolated.
	su, err := s.StartSignup(ctx, "new@example.com")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.FinishLoginLink(ctx, su.Link); !errors.Is(err, ErrNotFound) {
		t.Fatalf("signup link accepted by FinishLoginLink: %v", err)
	}
	if _, err := s.FinishResetLink(ctx, su.Link, "other-password"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("signup link accepted by FinishResetLink: %v", err)
	}
	a, err := s.FinishSignupCode(ctx, su.Browser, su.Code, "new-user-pass", true)
	if err != nil || !a.HasPassword || a.Email != "new@example.com" {
		t.Fatalf("finish signup: %+v %v", a, err)
	}
	if _, err := s.AuthenticatePassword(ctx, "new@example.com", "new-user-pass"); err != nil {
		t.Fatalf("sign in after signup: %v", err)
	}

	// Password reset revokes existing sessions.
	tok, _, _ := s.CreateSession(ctx, a.ID)
	rst, err := s.StartPasswordReset(ctx, "new@example.com")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.FinishResetCode(ctx, rst.Browser, rst.Code, "short"); !errors.Is(err, ErrPasswordTooShort) {
		t.Fatalf("short reset password: %v", err)
	}
	if _, err := s.FinishResetCode(ctx, rst.Browser, rst.Code, "brand-new-pass"); err != nil {
		t.Fatalf("finish reset: %v", err)
	}
	if _, err := s.SessionAccount(ctx, tok); !errors.Is(err, ErrNotFound) {
		t.Fatalf("old session survived password reset: %v", err)
	}
	if _, err := s.AuthenticatePassword(ctx, "new@example.com", "brand-new-pass"); err != nil {
		t.Fatalf("sign in with reset password: %v", err)
	}
}

// A wrong code or link never reaches Argon2id, and a bad password leaves
// the token for another try.
func TestTokensAreCheckedBeforeHashing(t *testing.T) {
	s := open(t)
	ctx := context.Background()
	account(t, s, "ana@example.com")
	rst, _ := s.StartPasswordReset(ctx, "ana@example.com")
	su, _ := s.StartSignup(ctx, "new@example.com")

	// Fill every Argon2id slot: anything that hashes now blocks.
	for range cap(argonSlots) {
		argonSlots <- struct{}{}
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		if _, err := s.FinishResetCode(ctx, rst.Browser, "000000", "new-password"); !errors.Is(err, ErrWrongCode) && rst.Code != "000000" {
			t.Errorf("wrong reset code: %v", err)
		}
		if _, err := s.FinishResetLink(ctx, "not-a-link", "new-password"); !errors.Is(err, ErrNotFound) {
			t.Errorf("bad reset link: %v", err)
		}
		if _, err := s.FinishSignupLink(ctx, "not-a-link", "new-password", true); !errors.Is(err, ErrNotFound) {
			t.Errorf("bad signup link: %v", err)
		}
		if _, err := s.FinishResetCode(ctx, rst.Browser, rst.Code, "short"); !errors.Is(err, ErrPasswordTooShort) {
			t.Errorf("short reset password: %v", err)
		}
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Error("a bad token or password was hashed")
	}
	for range cap(argonSlots) {
		<-argonSlots
	}
	<-done

	if _, err := s.FinishSignupCode(ctx, su.Browser, su.Code, "short", true); !errors.Is(err, ErrPasswordTooShort) {
		t.Fatalf("short signup password: %v", err)
	}
	if _, err := s.FinishSignupCode(ctx, su.Browser, su.Code, "long-enough", true); err != nil {
		t.Fatalf("signup after a short password: %v", err)
	}
	if _, err := s.FinishResetCode(ctx, rst.Browser, rst.Code, "new-password"); err != nil {
		t.Fatalf("reset after a short password: %v", err)
	}
}

// Confirming a sign-up for an address that has an account meanwhile
// changes nothing: it neither signs in nor sets the password.
func TestSignupNeverSetsAnExistingPassword(t *testing.T) {
	s := open(t)
	ctx := context.Background()
	su, _ := s.StartSignup(ctx, "ana@example.com")
	account(t, s, "ana@example.com")
	if _, err := s.FinishSignupLink(ctx, su.Link, "attacker-password", true); !errors.Is(err, ErrEmailTaken) {
		t.Fatalf("finish signup for an existing account: %v", err)
	}
	if a, _ := s.AccountByEmail(ctx, "ana@example.com"); a.HasPassword {
		t.Fatal("signup set an existing account's password")
	}

	// Closed registration: a confirmed new address still gets nothing.
	su, _ = s.StartSignup(ctx, "leo@example.com")
	if _, err := s.FinishSignupLink(ctx, su.Link, "leo-password", false); !errors.Is(err, ErrNotFound) {
		t.Fatalf("signup with registration closed: %v", err)
	}
}

func TestResetAndRevokeEndAccessTokens(t *testing.T) {
	s := open(t)
	ctx := context.Background()
	ana, p := account(t, s, "ana@example.com")
	dev, _ := pair(t, s, "switch", p)
	_, secret, err := s.CreateAccessToken(ctx, ana.ID, "script", []string{"saves:read"}, nil)
	if err != nil {
		t.Fatal(err)
	}

	rst, _ := s.StartPasswordReset(ctx, "ana@example.com")
	if _, err := s.FinishResetLink(ctx, rst.Link, "brand-new-pass"); err != nil {
		t.Fatal(err)
	}
	if tokens, _ := s.AccessTokens(ctx, ana.ID); len(tokens) != 0 {
		t.Fatalf("access tokens survived a reset: %v (%s)", tokens, secret)
	}
	if devices, _ := s.Devices(ctx, ana.ID); devices[0].Revoked {
		t.Fatal("a reset unlinked a device by itself")
	}

	s.CreateAccessToken(ctx, ana.ID, "script", []string{"saves:read"}, nil)
	if err := s.RevokeAllDevicesAndTokens(ctx, ana.ID); err != nil {
		t.Fatal(err)
	}
	if tokens, _ := s.AccessTokens(ctx, ana.ID); len(tokens) != 0 {
		t.Fatalf("access tokens survived revoking: %v", tokens)
	}
	if devices, _ := s.Devices(ctx, ana.ID); len(devices) != 1 || devices[0].ID != dev.ID || !devices[0].Revoked {
		t.Fatalf("devices after revoking: %+v", devices)
	}
}

func TestDeleteAccount(t *testing.T) {
	s := open(t)
	ctx := context.Background()
	owner, err := s.ClaimOwner(ctx, "owner@example.com")
	if err != nil {
		t.Fatal(err)
	}
	leo, leoPlayer := account(t, s, "leo@example.com")
	ana, p := account(t, s, "ana@example.com")

	// Give ana one of everything: two devices on one game, with a conflict
	// between them, a WebDAV device with a file, a pending pairing, blobs,
	// a session, a passkey, an identity, a token and a sign-in email.
	_, p1 := pair(t, s, "switch", p)
	_, p2 := pair(t, s, "pc", p)
	sw, pc := client{t, s, p1}, client{t, s, p2}
	sw.commit(save(t, "a"))
	if got := pc.commit(save(t, "b")).Action; got != syncrule.Conflict {
		t.Fatalf("got %s, want conflict", got)
	}
	_, webdavProf, _, err := s.CreateWebDAVDevice(ctx, ana.ID, "RetroArch", 0)
	if err != nil {
		t.Fatal(err)
	}
	h := save(t, "state").Entries()[0].SHA256
	if err := s.UpsertWebDAVFile(ctx, *webdavProf.PlayerID, "states/x.state", h, h[:32], 5); err != nil {
		t.Fatal(err)
	}
	code, _, _, _ := s.StartPairing(ctx, "Wii U", "wiiu")
	if err := s.ApprovePairing(ctx, ana.ID, code); err != nil {
		t.Fatal(err)
	}
	if err := s.ClaimBlob(ctx, ana.ID, h, 1, 0); err != nil {
		t.Fatal(err)
	}
	session, _, _ := s.CreateSession(ctx, ana.ID)
	if err := s.AddPasskey(ctx, ana.ID, []byte("cred"), "Mac", []byte("{}")); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SignInWithIdentity(ctx, "github", "42", "ana@example.com", false); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.CreateAccessToken(ctx, ana.ID, "script", []string{"saves:read"}, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := s.StartLogin(ctx, "ana@example.com"); err != nil {
		t.Fatal(err)
	}
	// Leo's things must survive.
	_, leoProf := pair(t, s, "leo's switch", leoPlayer)
	client{t, s, leoProf}.commit(save(t, "leo"))

	if err := s.DeleteAccount(ctx, owner.ID); !errors.Is(err, ErrOwnerAccount) {
		t.Fatalf("deleting the owner: %v", err)
	}
	if err := s.DeleteAccount(ctx, ana.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteAccount(ctx, ana.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("deleting twice: %v", err)
	}
	if _, err := s.Account(ctx, ana.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("account survived: %v", err)
	}
	if _, err := s.SessionAccount(ctx, session); !errors.Is(err, ErrNotFound) {
		t.Fatalf("session survived: %v", err)
	}
	for _, table := range []string{"players", "devices", "profiles", "lines", "snapshots", "bases", "conflicts",
		"pairings", "webdav_files", "account_blobs", "passkeys", "identities", "access_tokens"} {
		var n int
		q := "SELECT COUNT(*) FROM " + table
		switch table {
		case "players", "devices", "pairings", "account_blobs", "passkeys", "identities", "access_tokens":
			q += fmt.Sprintf(" WHERE account_id = %d", ana.ID)
		}
		if err := s.db.QueryRowContext(ctx, q).Scan(&n); err != nil {
			t.Fatal(err)
		}
		// Leo's sync made one line, snapshot, base, profile and the pairing
		// behind his device.
		want := 0
		switch table {
		case "profiles", "lines", "snapshots", "bases":
			want = 1
		}
		if n != want {
			t.Errorf("%s: %d rows left, want %d", table, n, want)
		}
	}
	var logins int
	s.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM login_tokens WHERE email = 'ana@example.com'").Scan(&logins)
	if logins != 0 {
		t.Errorf("%d sign-in emails left", logins)
	}
	if lines, _ := s.Lines(ctx, leo.ID); len(lines) != 1 {
		t.Fatalf("leo has %d lines left", len(lines))
	}
	// The address is free again.
	if _, err := s.CreateAccount(ctx, "ana@example.com"); err != nil {
		t.Fatalf("reusing the address: %v", err)
	}
}

func TestPlayerNames(t *testing.T) {
	s := open(t)
	ctx := context.Background()
	ana, _ := account(t, s, "ana@example.com")
	for _, bad := range []string{"", "   ", strings.Repeat("x", 65), "two\nlines", "bell\a"} {
		if _, err := s.CreatePlayer(ctx, ana.ID, bad); !errors.Is(err, ErrBadName) {
			t.Errorf("%q: %v", bad, err)
		}
	}
	if pl, err := s.CreatePlayer(ctx, ana.ID, "  Kid  "); err != nil || pl.Name != "Kid" {
		t.Fatalf("good name: %+v, %v", pl, err)
	}
}
