package agent

import (
	"context"
	"crypto/md5"
	"encoding/hex"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/bulgadev/crossaver/internal/blobstore"
	"github.com/bulgadev/crossaver/internal/client"
	"github.com/bulgadev/crossaver/internal/retroarch"
	"github.com/bulgadev/crossaver/internal/server"
	"github.com/bulgadev/crossaver/internal/store"
	"github.com/bulgadev/crossaver/internal/syncer"
)

func TestRetroArchLayoutAndConfig(t *testing.T) {
	dir := t.TempDir()
	customSaves := filepath.Join(dir, "my-saves")
	mkfile(t, filepath.Join(dir, "retroarch.cfg"), "savefile_directory = \":/my-saves\"\n")
	mkfile(t, filepath.Join(customSaves, "mGBA", "Pokemon Emerald.srm"), "srm-data")
	mkfile(t, filepath.Join(customSaves, "mGBA", "Pokemon Emerald.rtc"), "rtc-data")
	mkfile(t, filepath.Join(customSaves, "mGBA", "Pokemon Emerald.state0"), "ignored-state")
	mkfile(t, filepath.Join(customSaves, "Super Mario World.srm"), "smw-data")

	ra := &RetroArch{Dir: dir}
	profiles, err := ra.Profiles()
	if err != nil || len(profiles) != 1 || profiles[0].ID != "default" {
		t.Fatalf("profiles = %+v, %v", profiles, err)
	}
	saves, err := ra.Saves()
	if err != nil {
		t.Fatal(err)
	}
	if len(saves) != 2 {
		t.Fatalf("got %d saves, want 2: %+v", len(saves), saves)
	}

	pkmnInfo, _ := retroarch.ParseSavePath("mGBA/Pokemon Emerald.srm")
	foundPkmn := false
	for _, s := range saves {
		if s.Game == pkmnInfo.GameID {
			foundPkmn = true
			if s.Title != pkmnInfo.Title {
				t.Errorf("Title = %q, want %q", s.Title, pkmnInfo.Title)
			}
			m, err := s.Save.Manifest()
			if err != nil {
				t.Fatal(err)
			}
			if len(m.Entries()) != 2 {
				t.Errorf("expected 2 companion files (.srm + .rtc), got %+v", m.Entries())
			}
		}
	}
	if !foundPkmn {
		t.Fatalf("did not find %s in %+v", pkmnInfo.GameID, saves)
	}
}

func TestConfigRetroArchIsOptIn(t *testing.T) {
	// DefaultLocations must not include retroarch (WebDAV is the default).
	for _, e := range DefaultLocations() {
		if e.Type == "retroarch" {
			t.Fatalf("DefaultLocations unexpectedly contains retroarch: %+v", e)
		}
	}

	// Explicit emulator entry works.
	dir := t.TempDir()
	cfg := &Config{Emulators: []EmulatorEntry{{Type: "retroarch", Path: dir}}}
	ems, err := cfg.BuildEmulators()
	if err != nil || len(ems) != 1 || ems[0].Name() != "retroarch" {
		t.Fatalf("explicit retroarch BuildEmulators = %+v, %v", ems, err)
	}
}

func TestRetroArchWebDAVAndPCAgentInterop(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	blobs, err := blobstore.Open(filepath.Join(t.TempDir(), "blobs"))
	if err != nil {
		t.Fatal(err)
	}
	acc, err := st.CreateAccount(ctx, "interop@example.com")
	if err != nil {
		t.Fatal(err)
	}
	players, err := st.Players(ctx, acc.ID)
	if err != nil || len(players) != 1 {
		t.Fatalf("players: %v %v", players, err)
	}

	// Device 1: Phone via WebDAV Cloud Sync (default).
	_, _, webdavTok, err := st.CreateWebDAVDevice(ctx, acc.ID, "Phone RetroArch", players[0].ID)
	if err != nil {
		t.Fatal(err)
	}

	// Device 2: PC via optional crossaver PC Agent.
	code, poll, _, err := st.StartPairing(ctx, "Desktop PC", "agent")
	if err != nil {
		t.Fatal(err)
	}
	if err := st.ApprovePairing(ctx, acc.ID, code); err != nil {
		t.Fatal(err)
	}
	pcDev, pcTok, err := st.PollPairing(ctx, poll)
	if err != nil {
		t.Fatal(err)
	}
	pcProf, err := st.UpsertProfile(ctx, pcDev.ID, "retroarch:default", "RetroArch · Saves")
	if err != nil {
		t.Fatal(err)
	}
	if err := st.BindProfile(ctx, acc.ID, pcProf.ID, &players[0].ID); err != nil {
		t.Fatal(err)
	}

	srv := httptest.NewServer(server.Handler(server.Config{
		Store: st,
		Blobs: blobs,
		Log:   slog.New(slog.NewTextHandler(io.Discard, nil)),
	}))
	defer srv.Close()

	// 1. Phone uploads Pokemon Emerald (.srm + .rtc) through WebDAV Cloud Sync.
	putWebDAV := func(rel, body string) {
		t.Helper()
		req, _ := http.NewRequest(http.MethodPut, srv.URL+"/webdav/retroarch/"+rel, strings.NewReader(body))
		req.SetBasicAuth("crossaver", webdavTok)
		resp, err := srv.Client().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusCreated {
			t.Fatalf("PUT %s status = %d", rel, resp.StatusCode)
		}
	}
	putWebDAV("saves/mGBA/Pokemon%20Emerald.srm", "from-phone-v1")
	putWebDAV("saves/mGBA/Pokemon%20Emerald.rtc", "clock-v1")

	// 2. PC Agent starts with an empty RetroArch directory and pulls both files.
	pcDir := t.TempDir()
	mkfile(t, filepath.Join(pcDir, "retroarch.cfg"), "savefile_directory = \"default\"\n")
	ra := &RetroArch{Dir: pcDir}
	ag := &Agent{
		Emulators: []Emulator{ra},
		Engine:    &syncer.Engine{Client: client.New(srv.URL, pcTok), Log: slog.New(slog.NewTextHandler(io.Discard, nil))},
		Log:       slog.New(slog.NewTextHandler(io.Discard, nil)),
		processes: func() (map[string]bool, error) { return map[string]bool{}, nil },
	}
	results, _, err := ag.Pass(ctx)
	if err != nil {
		t.Fatalf("PC pull pass: %v", err)
	}
	if len(results) != 1 || results[0].Err != nil || results[0].Outcome.Action != "pull" {
		t.Fatalf("PC pull results = %+v", results)
	}
	srmFile := filepath.Join(pcDir, "saves", "mGBA", "Pokemon Emerald.srm")
	rtcFile := filepath.Join(pcDir, "saves", "mGBA", "Pokemon Emerald.rtc")
	gotSRM, err := os.ReadFile(srmFile)
	if err != nil || string(gotSRM) != "from-phone-v1" {
		t.Fatalf("pulled srm = %q, %v", gotSRM, err)
	}
	gotRTC, err := os.ReadFile(rtcFile)
	if err != nil || string(gotRTC) != "clock-v1" {
		t.Fatalf("pulled rtc = %q, %v", gotRTC, err)
	}

	// 3. User plays on PC and saves; PC Agent pushes the update.
	if err := os.WriteFile(srmFile, []byte("from-pc-v2"), 0o644); err != nil {
		t.Fatal(err)
	}
	results, _, err = ag.Pass(ctx)
	if err != nil {
		t.Fatalf("PC push pass: %v", err)
	}
	if len(results) != 1 || results[0].Err != nil || results[0].Outcome.Action != "push" {
		t.Fatalf("PC push results = %+v", results)
	}

	// 4. Phone fetches WebDAV manifest.server and sees the PC's updated MD5 + bytes!
	req, _ := http.NewRequest(http.MethodGet, srv.URL+"/webdav/retroarch/manifest.server", nil)
	req.SetBasicAuth("crossaver", webdavTok)
	resp, err := srv.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("manifest.server status = %d", resp.StatusCode)
	}
	var manifestEntries []struct {
		Path string `json:"path"`
		Hash string `json:"hash"`
	}
	if err := json.Unmarshal(raw, &manifestEntries); err != nil {
		t.Fatal(err)
	}
	wantSum := md5.Sum([]byte("from-pc-v2"))
	wantMD5 := hex.EncodeToString(wantSum[:])
	matched := false
	for _, e := range manifestEntries {
		if e.Path == "saves/mGBA/Pokemon Emerald.srm" {
			if e.Hash != wantMD5 {
				t.Fatalf("manifest MD5 = %s, want %s", e.Hash, wantMD5)
			}
			matched = true
		}
	}
	if !matched {
		t.Fatalf("saves/mGBA/Pokemon Emerald.srm not in manifest: %+v", manifestEntries)
	}

	// 5. Divergent offline edits between Phone (WebDAV) and PC (Agent) open a
	// crossaver conflict rather than losing either side!
	putWebDAV("saves/mGBA/Pokemon%20Emerald.srm", "phone-offline-v3")
	if err := os.WriteFile(srmFile, []byte("pc-offline-v3"), 0o644); err != nil {
		t.Fatal(err)
	}
	results, _, err = ag.Pass(ctx)
	if err != nil {
		t.Fatalf("PC conflict pass: %v", err)
	}
	if len(results) != 1 || results[0].Err != nil || results[0].Outcome.Action != "conflict" {
		t.Fatalf("expected conflict when Phone WebDAV and PC Agent both edited, got %+v", results)
	}
}
