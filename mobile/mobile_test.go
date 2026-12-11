package mobile

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/bulgadev/crossaver/internal/agent"
	"github.com/bulgadev/crossaver/internal/blobstore"
	"github.com/bulgadev/crossaver/internal/protocol"
	"github.com/bulgadev/crossaver/internal/server"
	"github.com/bulgadev/crossaver/internal/store"
)

func TestSupportedAndDiscoverEmulators(t *testing.T) {
	var specs []emulatorSpec
	if err := json.Unmarshal([]byte(SupportedEmulatorsJSON()), &specs); err != nil {
		t.Fatal(err)
	}
	if len(specs) < 10 {
		t.Fatalf("expected >=10 supported emulators, got %d", len(specs))
	}

	root := t.TempDir()
	// Create synthetic PPSSPP and Dolphin folders.
	pspSlot := filepath.Join(root, "PSP", "SAVEDATA", "ULUS10041DATA00")
	if err := os.MkdirAll(pspSlot, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(pspSlot, "DATA.BIN"), []byte("psp-save"), 0o644); err != nil {
		t.Fatal(err)
	}
	wiiData := filepath.Join(root, "Dolphin", "Wii", "title", "00010000", "524d4745", "data")
	if err := os.MkdirAll(wiiData, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(wiiData, "save.bin"), []byte("wii-save"), 0o644); err != nil {
		t.Fatal(err)
	}

	var found []discoveredEmulator
	if err := json.Unmarshal([]byte(DiscoverEmulatorsJSON(root)), &found); err != nil {
		t.Fatal(err)
	}
	byType := map[string]discoveredEmulator{}
	for _, f := range found {
		byType[f.Type] = f
	}
	if byType["ppsspp"].SavesCount != 1 {
		t.Fatalf("expected ppsspp with 1 save, got %+v", found)
	}
	if byType["dolphin"].SavesCount != 1 {
		t.Fatalf("expected dolphin with 1 save, got %+v", found)
	}
}

func TestMobilePairAndSyncEndToEnd(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(filepath.Join(t.TempDir(), "db.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	blobs, err := blobstore.Open(filepath.Join(t.TempDir(), "blobs"))
	if err != nil {
		t.Fatal(err)
	}
	acc, err := st.CreateAccount(ctx, "player@example.com")
	if err != nil {
		t.Fatal(err)
	}
	players, err := st.Players(ctx, acc.ID)
	if err != nil || len(players) == 0 {
		t.Fatalf("players: %v %v", players, err)
	}
	playerID := players[0].ID

	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	srv := httptest.NewServer(server.Handler(server.Config{Store: st, Blobs: blobs, Log: log}))
	t.Cleanup(srv.Close)

	// Pair two Android devices via mobile package API.
	pairDevice := func(name string) (string, int64) {
		raw, err := StartPairing(srv.URL, name)
		if err != nil {
			t.Fatal(err)
		}
		var pr protocol.PairResponse
		if err := json.Unmarshal([]byte(raw), &pr); err != nil {
			t.Fatal(err)
		}
		if err := st.ApprovePairing(ctx, acc.ID, pr.Code); err != nil {
			t.Fatal(err)
		}
		pollRaw, err := PollPairing(srv.URL, pr.PollSecret)
		if err != nil {
			t.Fatal(err)
		}
		var poll protocol.PollResponse
		if err := json.Unmarshal([]byte(pollRaw), &poll); err != nil {
			t.Fatal(err)
		}
		if poll.Status != "approved" || poll.Token == "" {
			t.Fatalf("unexpected poll response: %+v", poll)
		}
		return poll.Token, poll.DeviceID
	}

	tokA, devA := pairDevice("Pixel 9")
	tokB, devB := pairDevice("Retroid Pocket 5")

	// Device A has a PPSSPP save.
	dirA := t.TempDir()
	slotA := filepath.Join(dirA, "PSP", "SAVEDATA", "ULUS10041DATA00")
	if err := os.MkdirAll(slotA, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(slotA, "DATA.BIN"), []byte("hunter-rank-9"), 0o644); err != nil {
		t.Fatal(err)
	}

	// First sync before profile binding reports unbound profile.
	cfgA, _ := json.Marshal(syncConfig{
		Server:    srv.URL,
		Token:     tokA,
		Emulators: []agent.EmulatorEntry{{Type: "ppsspp", Path: dirA}},
	})
	repRaw, err := Sync(string(cfgA))
	if err != nil {
		t.Fatal(err)
	}
	var rep syncReport
	if err := json.Unmarshal([]byte(repRaw), &rep); err != nil {
		t.Fatal(err)
	}
	if rep.UnboundProfiles != 1 {
		t.Fatalf("expected 1 unbound profile, got %+v", rep)
	}

	// Bind device A's profile, then sync -> pushes save.
	profsA, _ := st.Profiles(ctx, acc.ID, devA)
	if len(profsA) != 1 {
		t.Fatalf("expected 1 profile on devA, got %+v", profsA)
	}
	if err := st.BindProfile(ctx, acc.ID, profsA[0].ID, &playerID); err != nil {
		t.Fatal(err)
	}
	repRaw, err = Sync(string(cfgA))
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal([]byte(repRaw), &rep); err != nil {
		t.Fatal(err)
	}
	if rep.Pushed != 1 || rep.Failed != 0 || len(rep.Results) != 1 || rep.Results[0].Line == 0 {
		t.Fatalf("expected 1 push with line id, got %+v", rep)
	}

	// Device B starts empty, registers profile, binds it, then pulls Device A's save.
	// Its folder is a document tree, as when the emulator shares it through
	// a DocumentsProvider.
	dirB := t.TempDir()
	const treeB = "content://org.ppsspp.ppsspp.provider/tree/root"
	useStorage(t, newFakeStorage(map[string]string{treeB: dirB}))
	cfgB, _ := json.Marshal(syncConfig{
		Server:    srv.URL,
		Token:     tokB,
		Emulators: []agent.EmulatorEntry{{Type: "ppsspp", Path: treeB}},
	})
	if _, err := Sync(string(cfgB)); err != nil {
		t.Fatal(err)
	}
	profsB, _ := st.Profiles(ctx, acc.ID, devB)
	if len(profsB) != 1 {
		t.Fatalf("expected 1 profile on devB, got %+v", profsB)
	}
	if err := st.BindProfile(ctx, acc.ID, profsB[0].ID, &playerID); err != nil {
		t.Fatal(err)
	}
	repRaw, err = Sync(string(cfgB))
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal([]byte(repRaw), &rep); err != nil {
		t.Fatal(err)
	}
	if rep.Pulled != 1 || rep.Failed != 0 {
		t.Fatalf("expected 1 pull on devB, got %+v", rep)
	}
	got, err := os.ReadFile(filepath.Join(dirB, "PSP", "SAVEDATA", "ULUS10041DATA00", "DATA.BIN"))
	if err != nil || string(got) != "hunter-rank-9" {
		t.Fatalf("device B save = %q, err = %v", got, err)
	}
}
