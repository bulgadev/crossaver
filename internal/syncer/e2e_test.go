package syncer_test

// End-to-end: a real server over HTTP, real folders on disk, and the same
// engine the PC agent runs. Two "devices" play and sync; the test checks
// what lands on each disk.

import (
	"context"
	"io"
	"log/slog"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/bulgadev/crossaver/internal/blobstore"
	"github.com/bulgadev/crossaver/internal/client"
	"github.com/bulgadev/crossaver/internal/protocol"
	"github.com/bulgadev/crossaver/internal/savefs"
	"github.com/bulgadev/crossaver/internal/server"
	"github.com/bulgadev/crossaver/internal/store"
	"github.com/bulgadev/crossaver/internal/syncer"
)

const game = "switch:0100F2C0115B6000"

type world struct {
	t     *testing.T
	store *store.Store
	url   string
	me    store.Player
}

func newWorld(t *testing.T) *world {
	dir := t.TempDir()
	st, err := store.Open(filepath.Join(dir, "db"))
	if err != nil {
		t.Fatal(err)
	}
	blobs, err := blobstore.Open(filepath.Join(dir, "blobs"))
	if err != nil {
		t.Fatal(err)
	}
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	ts := httptest.NewServer(server.Handler(server.Config{Store: st, Blobs: blobs, Log: log, Version: "test"}))
	t.Cleanup(func() { ts.Close(); st.Close() })
	me := firstPlayer(t, st)
	return &world{t: t, store: st, url: ts.URL, me: me}
}

type device struct {
	t      *testing.T
	engine *syncer.Engine
	save   savefs.Dir
	root   string
}

// pairDevice pairs over HTTP. The approval that a person would click in
// the panel is done on the store directly.
func (w *world) pairDevice(name string) *device {
	ctx := context.Background()
	start, err := client.StartPair(ctx, w.url, name, "agent")
	if err != nil {
		w.t.Fatal(err)
	}
	if err := w.store.ApprovePairing(ctx, w.me.AccountID, start.Code); err != nil {
		w.t.Fatal(err)
	}
	poll, err := client.PollPair(ctx, w.url, start.PollSecret)
	if err != nil || poll.Status != "approved" {
		w.t.Fatalf("poll: %+v %v", poll, err)
	}
	authed := client.New(w.url, poll.Token)
	if _, err := authed.Profiles(ctx, []protocol.Profile{{ID: "user0", Label: name + " user"}}); err != nil {
		w.t.Fatal(err)
	}
	profiles, _ := w.store.Profiles(ctx, w.me.AccountID, poll.DeviceID)
	if err := w.store.BindProfile(ctx, w.me.AccountID, profiles[0].ID, &w.me.ID); err != nil {
		w.t.Fatal(err)
	}

	root := w.t.TempDir()
	return &device{
		t:      w.t,
		engine: &syncer.Engine{Client: authed, Log: slog.New(slog.NewTextHandler(io.Discard, nil))},
		root:   root,
		save: savefs.Dir{Areas: map[string]string{
			"account": filepath.Join(root, "account"),
			"device":  filepath.Join(root, "device"),
		}},
	}
}

func (d *device) play(files map[string]string) {
	d.t.Helper()
	os.RemoveAll(filepath.Join(d.root, "account"))
	for name, content := range files {
		p := filepath.Join(d.root, "account", name)
		os.MkdirAll(filepath.Dir(p), 0o755)
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			d.t.Fatal(err)
		}
	}
}

func (d *device) read(name string) string {
	b, err := os.ReadFile(filepath.Join(d.root, "account", name))
	if err != nil {
		return "<missing>"
	}
	return string(b)
}

func (d *device) sync() syncer.Outcome {
	d.t.Helper()
	out, err := d.engine.Sync(context.Background(), syncer.Target{Game: game, Profile: "user0", Save: d.save})
	if err != nil {
		d.t.Fatal(err)
	}
	return out
}

func TestTwoDevicesTakeTurns(t *testing.T) {
	w := newWorld(t)
	sw, pc := w.pairDevice("switch"), w.pairDevice("pc")

	sw.play(map[string]string{"progress.bin": "chapter 1", "sub/options.ini": "volume=3"})
	if out := sw.sync(); out.Action != "push" || out.Uploaded != 2 {
		t.Fatalf("first push: %+v", out)
	}
	if out := pc.sync(); out.Action != "pull" {
		t.Fatalf("pc: %+v", out)
	}
	if pc.read("progress.bin") != "chapter 1" || pc.read("sub/options.ini") != "volume=3" {
		t.Fatal("pc did not receive the save")
	}

	// Only the changed file is uploaded the second time.
	pc.play(map[string]string{"progress.bin": "chapter 2", "sub/options.ini": "volume=3"})
	if out := pc.sync(); out.Action != "push" || out.Uploaded != 1 {
		t.Fatalf("pc push: %+v", out)
	}
	if out := sw.sync(); out.Action != "pull" || sw.read("progress.bin") != "chapter 2" {
		t.Fatalf("switch pull: %+v, has %q", out, sw.read("progress.bin"))
	}
	if out := sw.sync(); out.Action != "none" {
		t.Fatalf("settled switch: %+v", out)
	}
}

func TestConflictKeepsBothAndWaits(t *testing.T) {
	w := newWorld(t)
	ctx := context.Background()
	sw, pc := w.pairDevice("switch"), w.pairDevice("pc")

	sw.play(map[string]string{"progress.bin": "start"})
	sw.sync()
	pc.sync()

	sw.play(map[string]string{"progress.bin": "switch went left"})
	pc.play(map[string]string{"progress.bin": "pc went right"})
	sw.sync()
	if out := pc.sync(); out.Action != "conflict" {
		t.Fatalf("pc: %+v", out)
	}
	// While the conflict is open, nobody's save is touched.
	if out := pc.sync(); out.Action != "wait" || pc.read("progress.bin") != "pc went right" {
		t.Fatalf("pc while waiting: %+v, has %q", out, pc.read("progress.bin"))
	}

	conflicts, err := w.store.OpenConflicts(ctx, w.me.AccountID, 0)
	if err != nil || len(conflicts) != 1 {
		t.Fatalf("conflicts: %v %v", conflicts, err)
	}
	if _, err := w.store.ResolveConflict(ctx, w.me.AccountID, conflicts[0].ID, true); err != nil {
		t.Fatal(err)
	}
	if out := sw.sync(); out.Action != "pull" || sw.read("progress.bin") != "pc went right" {
		t.Fatalf("switch after resolution: %+v, has %q", out, sw.read("progress.bin"))
	}
	if out := pc.sync(); out.Action != "none" {
		t.Fatalf("pc after resolution: %+v", out)
	}
}

func TestUnboundProfileSyncsNothing(t *testing.T) {
	w := newWorld(t)
	d := w.pairDevice("switch")
	d.play(map[string]string{"progress.bin": "x"})
	out, err := d.engine.Sync(context.Background(), syncer.Target{Game: game, Profile: "guest", Save: d.save})
	if err != nil || out.Action != "unbound" {
		t.Fatalf("%+v %v", out, err)
	}
}

// firstPlayer makes an account and returns the player it starts with.
func firstPlayer(t *testing.T, st *store.Store) store.Player {
	t.Helper()
	ctx := context.Background()
	a, err := st.CreateAccount(ctx, "me@example.com")
	if err != nil {
		t.Fatal(err)
	}
	players, err := st.Players(ctx, a.ID)
	if err != nil || len(players) == 0 {
		t.Fatalf("players: %v, %v", players, err)
	}
	return players[0]
}
