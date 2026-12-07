package store

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/bulgadev/crossaver/internal/manifest"
	"github.com/bulgadev/crossaver/internal/syncrule"
)

const game = "switch:0100F2C0115B6000"

func open(t *testing.T) *Store {
	t.Helper()
	s, err := Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

func save(t *testing.T, content string) manifest.Manifest {
	t.Helper()
	sum := sha256.Sum256([]byte(content))
	m, err := manifest.New([]manifest.Entry{{
		Path: "account/save.dat", Size: int64(len(content)), SHA256: hex.EncodeToString(sum[:]),
	}})
	if err != nil {
		t.Fatal(err)
	}
	return m
}

// account makes an account and returns it with its first player.
func account(t *testing.T, s *Store, email string) (Account, Player) {
	t.Helper()
	ctx := context.Background()
	a, err := s.CreateAccount(ctx, email)
	if err != nil {
		t.Fatal(err)
	}
	players, err := s.Players(ctx, a.ID)
	if err != nil || len(players) != 1 {
		t.Fatalf("a new account has players %v, %v", players, err)
	}
	return a, players[0]
}

// pair runs the whole pairing flow and returns a device with one profile
// bound to player.
func pair(t *testing.T, s *Store, name string, player Player) (Device, Profile) {
	t.Helper()
	ctx := context.Background()
	code, poll, _, err := s.StartPairing(ctx, name, "switch")
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.PollPairing(ctx, poll); !errors.Is(err, ErrPairingPending) {
		t.Fatalf("poll before approval: %v", err)
	}
	if err := s.ApprovePairing(ctx, player.AccountID, code); err != nil {
		t.Fatal(err)
	}
	dev, token, err := s.PollPairing(ctx, poll)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.PollPairing(ctx, poll); !errors.Is(err, ErrNotFound) {
		t.Fatalf("token handed out twice: %v", err)
	}
	if got, err := s.DeviceByToken(ctx, token); err != nil || got.ID != dev.ID {
		t.Fatalf("token does not authenticate: %v", err)
	}
	prof, err := s.UpsertProfile(ctx, dev.ID, "user-"+name, name+" user")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.BindProfile(ctx, player.AccountID, prof.ID, &player.ID); err != nil {
		t.Fatal(err)
	}
	return dev, prof
}

type client struct {
	t    *testing.T
	s    *Store
	prof Profile
}

func (c client) plan(local manifest.Manifest) Plan {
	c.t.Helper()
	p, err := c.s.PlanSync(context.Background(), SyncRequest{ProfileID: c.prof.ID, GameID: game, Local: local})
	if err != nil {
		c.t.Fatal(err)
	}
	return p
}

func (c client) commit(local manifest.Manifest) CommitResult {
	c.t.Helper()
	r, err := c.s.Commit(context.Background(), SyncRequest{ProfileID: c.prof.ID, GameID: game, Local: local})
	if err != nil {
		c.t.Fatal(err)
	}
	return r
}

func TestPushPullAck(t *testing.T) {
	s := open(t)
	ctx := context.Background()
	_, me := account(t, s, "me@example.com")
	_, p1 := pair(t, s, "switch", me)
	_, p2 := pair(t, s, "pc", me)
	sw, pc := client{t, s, p1}, client{t, s, p2}

	a := save(t, "progress A")
	if got := sw.plan(a).Action; got != syncrule.Push {
		t.Fatalf("first upload: %s", got)
	}
	if got := sw.commit(a).Action; got != syncrule.Push {
		t.Fatalf("commit: %s", got)
	}

	plan := pc.plan(manifest.Manifest{})
	if plan.Action != syncrule.Pull || plan.Head.ContentHash != a.Hash() {
		t.Fatalf("pc should pull A, got %+v", plan)
	}
	if err := s.Ack(ctx, p2.ID, plan.LineID, plan.Head.ID, a.Hash()); err != nil {
		t.Fatal(err)
	}

	b := save(t, "progress B")
	if got := pc.plan(b).Action; got != syncrule.Push {
		t.Fatalf("pc after playing: %s", got)
	}
	pc.commit(b)
	if got := sw.plan(a).Action; got != syncrule.Pull {
		t.Fatalf("switch should pull B, got %s", got)
	}
}

func TestAckRejectsWrongContent(t *testing.T) {
	s := open(t)
	ctx := context.Background()
	_, me := account(t, s, "me@example.com")
	_, p1 := pair(t, s, "switch", me)
	c := client{t, s, p1}
	a := save(t, "A")
	res := c.commit(a)
	if err := s.Ack(ctx, p1.ID, res.Snapshot.LineID, res.Snapshot.ID, save(t, "half written").Hash()); err == nil {
		t.Fatal("ack with the wrong content was accepted")
	}
}

// Two devices plan a push from the same base; the second to commit must not
// overwrite the first.
func TestRacingPushesBecomeAConflict(t *testing.T) {
	s := open(t)
	ctx := context.Background()
	acct, me := account(t, s, "me@example.com")
	_, p1 := pair(t, s, "switch", me)
	_, p2 := pair(t, s, "pc", me)
	sw, pc := client{t, s, p1}, client{t, s, p2}

	base := save(t, "base")
	sw.commit(base)
	plan := pc.plan(manifest.Manifest{})
	if err := s.Ack(ctx, p2.ID, plan.LineID, plan.Head.ID, base.Hash()); err != nil {
		t.Fatal(err)
	}

	x, y := save(t, "switch progress"), save(t, "pc progress")
	if sw.plan(x).Action != syncrule.Push || pc.plan(y).Action != syncrule.Push {
		t.Fatal("both should be told to push")
	}
	if got := sw.commit(x).Action; got != syncrule.Push {
		t.Fatalf("first commit: %s", got)
	}
	if got := pc.commit(y).Action; got != syncrule.Conflict {
		t.Fatalf("second commit: %s, want conflict", got)
	}

	line, _ := s.LineByID(ctx, acct.ID, plan.LineID)
	if line.Head.ContentHash != x.Hash() || line.OpenConflicts != 1 {
		t.Fatalf("head %s, conflicts %d", line.Head.ContentHash, line.OpenConflicts)
	}
	if got := pc.plan(y).Action; got != syncrule.Wait {
		t.Fatalf("pc while in conflict: %s", got)
	}

	conflicts, _ := s.OpenConflicts(ctx, acct.ID, plan.LineID)
	if _, err := s.ResolveConflict(ctx, acct.ID, conflicts[0].ID, true); err != nil {
		t.Fatal(err)
	}
	if got := pc.plan(y).Action; got != syncrule.None {
		t.Fatalf("pc after its side won: %s", got)
	}
	if got := sw.plan(x).Action; got != syncrule.Pull {
		t.Fatalf("switch after pc's side won: %s", got)
	}
}

func TestUnboundProfileIsRefused(t *testing.T) {
	s := open(t)
	ctx := context.Background()
	_, me := account(t, s, "me@example.com")
	dev, _ := pair(t, s, "switch", me)
	stranger, _ := s.UpsertProfile(ctx, dev.ID, "guest", "Guest")
	_, err := s.PlanSync(ctx, SyncRequest{ProfileID: stranger.ID, GameID: game, Local: save(t, "x")})
	if !errors.Is(err, ErrUnbound) {
		t.Fatalf("err = %v", err)
	}
}

func TestPairingExpires(t *testing.T) {
	s := open(t)
	ctx := context.Background()
	now := time.Unix(1_800_000_000, 0)
	s.SetClock(func() time.Time { return now })
	acct, _ := account(t, s, "me@example.com")
	code, poll, _, _ := s.StartPairing(ctx, "switch", "switch")
	now = now.Add(PairingTTL + time.Second)
	if err := s.ApprovePairing(ctx, acct.ID, code); !errors.Is(err, ErrNotFound) {
		t.Fatalf("approved an expired code: %v", err)
	}
	if _, _, err := s.PollPairing(ctx, poll); !errors.Is(err, ErrNotFound) {
		t.Fatalf("poll after expiry: %v", err)
	}
}

func TestApproveIsForgiving(t *testing.T) {
	s := open(t)
	ctx := context.Background()
	acct, _ := account(t, s, "me@example.com")
	code, _, _, _ := s.StartPairing(ctx, "switch", "switch")
	typed := " " + strings.ToLower(code[:4]+code[5:]) + " " // no dash, spaces, lower case
	if err := s.ApprovePairing(ctx, acct.ID, typed); err != nil {
		t.Fatalf("approve %q: %v", typed, err)
	}
}

func TestRevokedDeviceCannotAuthenticate(t *testing.T) {
	s := open(t)
	ctx := context.Background()
	acct, _ := account(t, s, "me@example.com")
	code, poll, _, _ := s.StartPairing(ctx, "switch", "switch")
	s.ApprovePairing(ctx, acct.ID, code)
	dev, token, _ := s.PollPairing(ctx, poll)
	if err := s.RevokeDevice(ctx, acct.ID, dev.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.DeviceByToken(ctx, token); !errors.Is(err, ErrNotFound) {
		t.Fatalf("revoked token works: %v", err)
	}
}

func TestRestoreKeepsHistory(t *testing.T) {
	s := open(t)
	ctx := context.Background()
	acct, me := account(t, s, "me@example.com")
	_, p := pair(t, s, "switch", me)
	c := client{t, s, p}
	first := c.commit(save(t, "one")).Snapshot
	c.commit(save(t, "two"))
	restored, err := s.Restore(ctx, acct.ID, first.ID)
	if err != nil {
		t.Fatal(err)
	}
	if restored.ID == first.ID || restored.ContentHash != first.ContentHash {
		t.Fatalf("restore should add a new snapshot with old content: %+v", restored)
	}
	hist, _ := s.History(ctx, acct.ID, first.LineID)
	if len(hist) != 3 {
		t.Fatalf("history has %d snapshots, want 3", len(hist))
	}
	if got := c.plan(save(t, "two")).Action; got != syncrule.Pull {
		t.Fatalf("device should pull the restored save, got %s", got)
	}
}

func TestSchemaReopens(t *testing.T) {
	path := filepath.Join(t.TempDir(), "x.db")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	s.Close()
	s, err = Open(path)
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	s.Close()
}
