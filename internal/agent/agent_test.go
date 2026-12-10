package agent

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/bulgadev/crossaver/internal/blobstore"
	"github.com/bulgadev/crossaver/internal/client"
	"github.com/bulgadev/crossaver/internal/protocol"
	"github.com/bulgadev/crossaver/internal/server"
	"github.com/bulgadev/crossaver/internal/store"
	"github.com/bulgadev/crossaver/internal/syncer"
)

type testServer struct {
	t     *testing.T
	url   string
	store *store.Store
	me    store.Player
}

func newTestServer(t *testing.T) *testServer {
	dir := t.TempDir()
	st, err := store.Open(filepath.Join(dir, "db"))
	if err != nil {
		t.Fatal(err)
	}
	blobs, _ := blobstore.Open(filepath.Join(dir, "blobs"))
	quiet := slog.New(slog.NewTextHandler(io.Discard, nil))
	ts := httptest.NewServer(server.Handler(server.Config{Store: st, Blobs: blobs, Log: quiet}))
	t.Cleanup(func() { ts.Close(); st.Close() })
	me := firstPlayer(t, st)
	return &testServer{t: t, url: ts.URL, store: st, me: me}
}

// agentFor pairs a new device and returns an agent for one emulator. The
// first pass reports the emulator's profiles; every profile is then bound to
// the test player, as a person would do in the panel.
func (s *testServer) agentFor(e Emulator) *Agent {
	ctx := context.Background()
	start, err := client.StartPair(ctx, s.url, e.Name(), "agent")
	if err != nil {
		s.t.Fatal(err)
	}
	s.store.ApprovePairing(ctx, s.me.AccountID, start.Code)
	poll, err := client.PollPair(ctx, s.url, start.PollSecret)
	if err != nil {
		s.t.Fatal(err)
	}
	quiet := slog.New(slog.NewTextHandler(io.Discard, nil))
	a := &Agent{
		Emulators: []Emulator{e},
		Engine:    &syncer.Engine{Client: client.New(s.url, poll.Token), Log: quiet},
		Log:       quiet,
		processes: func() (map[string]bool, error) { return map[string]bool{}, nil },
	}
	a.Pass(ctx)
	profiles, _ := s.store.Profiles(ctx, s.me.AccountID, poll.DeviceID)
	for _, p := range profiles {
		s.store.BindProfile(ctx, s.me.AccountID, p.ID, &s.me.ID)
	}
	return a
}

func pass(t *testing.T, a *Agent) map[string]string {
	t.Helper()
	results, _, err := a.Pass(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]string{}
	for _, r := range results {
		if r.Err != nil {
			t.Fatalf("%s %s: %v", r.Emulator, r.Game, r.Err)
		}
		out[r.Game] = r.Outcome.Action
	}
	return out
}

func read(t *testing.T, p string) string {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		return "<missing>"
	}
	return string(b)
}

const zelda = "switch:0100F2C0115B6000"

// A save made in Eden reaches Ryujinx's index-named folder, and back.
func TestEdenToRyujinxAndBack(t *testing.T) {
	srv := newTestServer(t)

	edenDir := t.TempDir()
	writeProfilesDat(t, filepath.Join(edenDir, "nand"), "bulga")
	edenSave := filepath.Join(edenDir, "nand/user/save/0000000000000000", edenUID, "0100F2C0115B6000")
	mkfile(t, filepath.Join(edenSave, "progress.sav"), "made in eden")

	ryuDir := t.TempDir()
	mkfile(t, filepath.Join(ryuDir, "system/Profiles.json"),
		`{"profiles":[{"user_id":"00000000000000010000000000000000","name":"RyuPlayer"}]}`)
	idx := buildIndex([]idxEntry{{program: 0x0100F2C0115B6000, high: 1, typ: saveTypeAcct, saveID: 9, space: spaceUser}})
	mkfile(t, filepath.Join(ryuDir, "bis/system/save/8000000000000000/0/imkvdb.arc"), string(idx))
	ryuSave := filepath.Join(ryuDir, "bis/user/save/0000000000000009/0")
	os.MkdirAll(ryuSave, 0o755)

	eden := srv.agentFor(&Yuzu{Flavor: "eden", Dir: edenDir})
	ryu := srv.agentFor(&Ryujinx{Dir: ryuDir})

	if got := pass(t, eden)[zelda]; got != protocol.ActionPush {
		t.Fatalf("eden: %s", got)
	}
	if got := pass(t, ryu)[zelda]; got != protocol.ActionPull {
		t.Fatalf("ryujinx: %s", got)
	}
	if got := read(t, filepath.Join(ryuSave, "progress.sav")); got != "made in eden" {
		t.Fatalf("ryujinx has %q", got)
	}

	mkfile(t, filepath.Join(ryuSave, "progress.sav"), "continued in ryujinx")
	if got := pass(t, ryu)[zelda]; got != protocol.ActionPush {
		t.Fatalf("ryujinx push: %s", got)
	}
	if got := pass(t, eden)[zelda]; got != protocol.ActionPull {
		t.Fatalf("eden pull: %s", got)
	}
	if got := read(t, filepath.Join(edenSave, "progress.sav")); got != "continued in ryujinx" {
		t.Fatalf("eden has %q", got)
	}
}

// A second Eden install that never ran the game still receives it.
func TestPullGameNeverPlayedHere(t *testing.T) {
	srv := newTestServer(t)
	first, second := t.TempDir(), t.TempDir()
	for _, d := range []string{first, second} {
		writeProfilesDat(t, filepath.Join(d, "nand"), "bulga")
	}
	mkfile(t, filepath.Join(first, "nand/user/save/0000000000000000", edenUID, "0100F2C0115B6000", "progress.sav"), "hello")

	a := srv.agentFor(&Yuzu{Flavor: "eden", Dir: first})
	b := srv.agentFor(&Yuzu{Flavor: "eden", Dir: second})
	pass(t, a)
	if got := pass(t, b)[zelda]; got != protocol.ActionPull {
		t.Fatalf("second eden: %s", got)
	}
	p := filepath.Join(second, "nand/user/save/0000000000000000", edenUID, "0100F2C0115B6000", "progress.sav")
	if read(t, p) != "hello" {
		t.Fatalf("not written to %s", p)
	}
}

// Nothing is touched while the emulator is open.
func TestRunningEmulatorIsLeftAlone(t *testing.T) {
	srv := newTestServer(t)
	dir := t.TempDir()
	writeProfilesDat(t, filepath.Join(dir, "nand"), "bulga")
	mkfile(t, filepath.Join(dir, "nand/user/save/0000000000000000", edenUID, "0100F2C0115B6000", "progress.sav"), "x")
	a := srv.agentFor(&Yuzu{Flavor: "eden", Dir: dir})
	a.processes = func() (map[string]bool, error) { return map[string]bool{"eden": true}, nil }
	results, skipped, err := a.Pass(context.Background())
	if err != nil || len(results) != 0 || len(skipped) != 1 {
		t.Fatalf("results %v skipped %v err %v", results, skipped, err)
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

// Closing the emulator syncs its saves right away, not at the next tick of
// the interval; Wake does the same, and a paused agent makes no passes.
func TestRunSyncsWhenEmulatorCloses(t *testing.T) {
	srv := newTestServer(t)
	dir := t.TempDir()
	writeProfilesDat(t, filepath.Join(dir, "nand"), "bulga")
	mkfile(t, filepath.Join(dir, "nand/user/save/0000000000000000", edenUID, "0100F2C0115B6000", "progress.sav"), "x")
	a := srv.agentFor(&Yuzu{Flavor: "eden", Dir: dir})

	var open atomic.Bool
	open.Store(true)
	a.processes = func() (map[string]bool, error) { return map[string]bool{"eden": open.Load()}, nil }
	a.CheckEvery = 5 * time.Millisecond
	wake := make(chan struct{})
	a.Wake = wake
	passes := make(chan Status, 10)
	a.OnPass = func(s Status) { passes <- s }

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- a.Run(ctx, time.Hour) }()

	next := func() Status {
		t.Helper()
		select {
		case s := <-passes:
			return s
		case <-time.After(5 * time.Second):
			t.Fatal("no pass")
			return Status{}
		}
	}
	if s := next(); len(s.Running) != 1 || len(s.Results) != 0 {
		t.Fatalf("first pass with eden open: %+v", s)
	}
	open.Store(false)
	if s := next(); len(s.Running) != 0 || len(s.Results) != 1 || s.Results[0].Outcome.Action != "push" {
		t.Fatalf("pass after eden closed: %+v", s)
	}

	a.SetPaused(true)
	wake <- struct{}{}
	if s := next(); !s.Paused || len(s.Results) != 0 {
		t.Fatalf("paused pass: %+v", s)
	}
	a.SetPaused(false)
	wake <- struct{}{}
	if s := next(); s.Paused || len(s.Results) != 1 {
		t.Fatalf("pass on wake: %+v", s)
	}
	cancel()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatalf("Run returned %v", err)
	}
}

// An emulator that opens after the pass checked it gets no pull: the check
// runs again right before writing.
func TestPullHeldWhenEmulatorStartsMidPass(t *testing.T) {
	srv := newTestServer(t)
	dirA, dirB := t.TempDir(), t.TempDir()
	mkfile(t, filepath.Join(dirA, "Mario.srm"), "from a")
	a := srv.agentFor(&RetroArch{Dir: dirA})
	b := srv.agentFor(&RetroArch{Dir: dirB})
	pass(t, a)

	calls := 0
	b.processes = func() (map[string]bool, error) {
		calls++
		return map[string]bool{"retroarch": calls > 1}, nil
	}
	results, _, err := b.Pass(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(results) != 1 || !errors.Is(results[0].Err, errStarted) {
		t.Fatalf("results = %+v", results)
	}
	if got := read(t, filepath.Join(dirB, "Mario.srm")); got != "<missing>" {
		t.Fatalf("pulled while running: %q", got)
	}

	b.processes = func() (map[string]bool, error) { return map[string]bool{}, nil }
	pass(t, b)
	if got := read(t, filepath.Join(dirB, "Mario.srm")); got != "from a" {
		t.Fatalf("after close: %q", got)
	}
}
