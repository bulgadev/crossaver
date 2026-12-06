// Package coreinterop checks that the C++ console engine and the Go engine
// agree: they sync the same save through a real server and must end up
// with identical bytes. It drives the tsv-core binary, so it only runs when
// TSV_CORE_BIN points at one (ctest in console/core sets it).
package coreinterop

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/bulgadev/transaver/internal/blobstore"
	"github.com/bulgadev/transaver/internal/client"
	"github.com/bulgadev/transaver/internal/protocol"
	"github.com/bulgadev/transaver/internal/savefs"
	"github.com/bulgadev/transaver/internal/server"
	"github.com/bulgadev/transaver/internal/store"
	"github.com/bulgadev/transaver/internal/syncer"
)

const (
	game    = "switch:0100F2C0115B6000"
	profile = "switch:EC573727F509799675F6E5112C581D7E"
)

type env struct {
	t     *testing.T
	bin   string
	url   string
	store *store.Store
	me    store.Player
	// handler is the server, for serving it over TLS as well.
	handler http.Handler
}

func setup(t *testing.T) *env {
	bin := os.Getenv("TSV_CORE_BIN")
	if bin == "" {
		t.Skip("TSV_CORE_BIN not set; build console/core and run ctest")
	}
	dir := t.TempDir()
	st, err := store.Open(filepath.Join(dir, "db"))
	if err != nil {
		t.Fatal(err)
	}
	blobs, _ := blobstore.Open(filepath.Join(dir, "blobs"))
	quiet := slog.New(slog.NewTextHandler(io.Discard, nil))
	h := server.Handler(server.Config{Store: st, Blobs: blobs, Log: quiet})
	ts := httptest.NewServer(h)
	t.Cleanup(func() { ts.Close(); st.Close() })
	me := firstPlayer(t, st)
	return &env{t: t, bin: bin, url: ts.URL, store: st, me: me, handler: h}
}

// pair returns a token for a new device whose profile is bound to the
// player, as if someone had approved it and picked a player in the panel.
func (e *env) pair(name string) string {
	ctx := context.Background()
	start, err := client.StartPair(ctx, e.url, name, "console")
	if err != nil {
		e.t.Fatal(err)
	}
	if err := e.store.ApprovePairing(ctx, e.me.AccountID, start.Code); err != nil {
		e.t.Fatal(err)
	}
	poll, err := client.PollPair(ctx, e.url, start.PollSecret)
	if err != nil {
		e.t.Fatal(err)
	}
	c := client.New(e.url, poll.Token)
	if _, err := c.Profiles(ctx, []protocol.Profile{{ID: profile}}); err != nil {
		e.t.Fatal(err)
	}
	profiles, _ := e.store.Profiles(ctx, e.me.AccountID, poll.DeviceID)
	for _, p := range profiles {
		if err := e.store.BindProfile(ctx, e.me.AccountID, p.ID, &e.me.ID); err != nil {
			e.t.Fatal(err)
		}
	}
	return poll.Token
}

// cpp runs one sync with the C++ engine and returns its action.
func (e *env) cpp(token, acct, dev string) string {
	e.t.Helper()
	cmd := exec.Command(e.bin, "sync", e.url, token, game, profile, acct, dev)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		e.t.Fatalf("tsv-core: %v\n%s", err, stderr.String())
	}
	for _, f := range strings.Fields(string(out)) {
		if a, ok := strings.CutPrefix(f, "action="); ok {
			return a
		}
	}
	e.t.Fatalf("tsv-core printed %q", out)
	return ""
}

// golang runs one sync with the Go engine.
func (e *env) golang(token, acct, dev string) string {
	e.t.Helper()
	quiet := slog.New(slog.NewTextHandler(io.Discard, nil))
	eng := &syncer.Engine{Client: client.New(e.url, token), Log: quiet}
	out, err := eng.Sync(context.Background(), syncer.Target{
		Game: game, Profile: profile,
		Save: savefs.Dir{Areas: map[string]string{"account": acct, "device": dev}},
	})
	if err != nil {
		e.t.Fatal(err)
	}
	return out.Action
}

func write(t *testing.T, root string, files map[string]string) {
	t.Helper()
	for p, data := range files {
		full := filepath.Join(root, filepath.FromSlash(p))
		os.MkdirAll(filepath.Dir(full), 0o755)
		if err := os.WriteFile(full, []byte(data), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func tree(t *testing.T, root string) map[string]string {
	t.Helper()
	out := map[string]string{}
	filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		b, _ := os.ReadFile(p)
		rel, _ := filepath.Rel(root, p)
		out[filepath.ToSlash(rel)] = string(b)
		return nil
	})
	return out
}

func same(t *testing.T, a, b string) {
	t.Helper()
	ta, tb := tree(t, a), tree(t, b)
	if len(ta) != len(tb) {
		t.Fatalf("%s has %d files, %s has %d", a, len(ta), b, len(tb))
	}
	for p, d := range ta {
		if tb[p] != d {
			t.Fatalf("%s differs", p)
		}
	}
}

func TestCoreAndGoAgree(t *testing.T) {
	e := setup(t)
	console, pc := e.pair("switch"), e.pair("pc")
	cA, cD := filepath.Join(t.TempDir(), "acct"), filepath.Join(t.TempDir(), "dev")
	gA, gD := filepath.Join(t.TempDir(), "acct"), filepath.Join(t.TempDir(), "dev")

	// Names chosen to catch disagreements: nesting, an empty file, a
	// non-ASCII name, and names whose byte order differs from a naive
	// case-insensitive or UTF-16 sort.
	big := strings.Repeat("0123456789abcdef", 70000) // > 1 MiB, several reads
	write(t, cA, map[string]string{
		"progress.sav": "made on the console", "slot/B.dat": big, "slot/a.dat": "",
		"Z.bin": "z", "été.sav": "summer",
	})
	write(t, cD, map[string]string{"options.bin": "device wide"})

	if a := e.cpp(console, cA, cD); a != protocol.ActionPush {
		t.Fatalf("console first sync: %s", a)
	}
	if a := e.golang(pc, gA, gD); a != protocol.ActionPull {
		t.Fatalf("pc first sync: %s", a)
	}
	same(t, cA, gA)
	same(t, cD, gD)

	// Both read their own result back as in sync.
	if a := e.cpp(console, cA, cD); a != protocol.ActionNone {
		t.Fatalf("console resync: %s", a)
	}
	if a := e.golang(pc, gA, gD); a != protocol.ActionNone {
		t.Fatalf("pc resync: %s", a)
	}

	// The PC plays on; the console pulls, including a deletion.
	write(t, gA, map[string]string{"progress.sav": "continued on the pc"})
	os.Remove(filepath.Join(gA, "Z.bin"))
	if a := e.golang(pc, gA, gD); a != protocol.ActionPush {
		t.Fatalf("pc push: %s", a)
	}
	if a := e.cpp(console, cA, cD); a != protocol.ActionPull {
		t.Fatalf("console pull: %s", a)
	}
	same(t, cA, gA)

	// Both play offline: the second to sync gets a conflict, and nothing
	// is overwritten.
	write(t, cA, map[string]string{"progress.sav": "console offline"})
	write(t, gA, map[string]string{"progress.sav": "pc offline"})
	if a := e.cpp(console, cA, cD); a != protocol.ActionPush {
		t.Fatalf("console offline push: %s", a)
	}
	if a := e.golang(pc, gA, gD); a != protocol.ActionConflict {
		t.Fatalf("pc offline: %s", a)
	}
	if got := tree(t, gA)["progress.sav"]; got != "pc offline" {
		t.Fatalf("conflict overwrote the pc save: %q", got)
	}
	if got := tree(t, cA)["progress.sav"]; got != "console offline" {
		t.Fatalf("conflict touched the console save: %q", got)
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
