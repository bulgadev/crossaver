package agent

import (
	"context"
	"crypto/md5"
	"crypto/sha256"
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
	"github.com/bulgadev/crossaver/internal/manifest"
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

	// 5. Phone saves offline without having read the PC's version. Its
	// upload opens a conflict rather than replacing the PC's save.
	putWebDAV("saves/mGBA/Pokemon%20Emerald.srm", "phone-offline-v3")
	lines, err := st.Lines(ctx, acc.ID)
	if err != nil || len(lines) != 1 {
		t.Fatalf("lines: %+v, %v", lines, err)
	}
	if lines[0].Head.ID != results[0].Outcome.Snapshot {
		t.Fatalf("head = %d, want the PC's %d", lines[0].Head.ID, results[0].Outcome.Snapshot)
	}
	if open, err := st.OpenConflicts(ctx, acc.ID, lines[0].ID); err != nil || len(open) != 1 {
		t.Fatalf("open conflicts = %+v, %v", open, err)
	}

	// 6. Phone downloads the current save, which settles its conflict, and
	// saves on top of it: that upload becomes the head, and the PC pulls it.
	req, _ = http.NewRequest(http.MethodGet, srv.URL+"/webdav/retroarch/saves/mGBA/Pokemon%20Emerald.srm", nil)
	req.SetBasicAuth("crossaver", webdavTok)
	resp, err = srv.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ = io.ReadAll(resp.Body)
	resp.Body.Close()
	if string(raw) != "from-pc-v2" {
		t.Fatalf("GET srm = %q, want the PC's save", raw)
	}
	putWebDAV("saves/mGBA/Pokemon%20Emerald.srm", "phone-v4")
	if open, err := st.OpenConflicts(ctx, acc.ID, lines[0].ID); err != nil || len(open) != 0 {
		t.Fatalf("open conflicts after reading the head = %+v, %v", open, err)
	}
	results, _, err = ag.Pass(ctx)
	if err != nil || len(results) != 1 || results[0].Err != nil || results[0].Outcome.Action != "pull" {
		t.Fatalf("PC pass after phone-v4 = %+v, %v", results, err)
	}
	if got, _ := os.ReadFile(srmFile); string(got) != "phone-v4" {
		t.Fatalf("PC srm = %q, want phone-v4", got)
	}

	// 7. Both edit offline again: the PC's push lands first, so the phone's
	// upload, built on phone-v4, is the conflict.
	if err := os.WriteFile(srmFile, []byte("pc-offline-v5"), 0o644); err != nil {
		t.Fatal(err)
	}
	results, _, err = ag.Pass(ctx)
	if err != nil || len(results) != 1 || results[0].Err != nil || results[0].Outcome.Action != "push" {
		t.Fatalf("PC push pass = %+v, %v", results, err)
	}
	putWebDAV("saves/mGBA/Pokemon%20Emerald.srm", "phone-offline-v5")
	if open, err := st.OpenConflicts(ctx, acc.ID, lines[0].ID); err != nil || len(open) != 1 {
		t.Fatalf("open conflicts = %+v, %v", open, err)
	}
	results, _, err = ag.Pass(ctx)
	if err != nil || len(results) != 1 || results[0].Err != nil || results[0].Outcome.Action != "none" {
		t.Fatalf("PC pass during the phone's conflict = %+v, %v", results, err)
	}
}

// replaceWith pulls files (manifest path -> content) into a save.
func replaceWith(s syncer.Save, files map[string]string) error {
	var entries []manifest.Entry
	byHash := map[string]string{}
	for p, body := range files {
		sum := sha256.Sum256([]byte(body))
		h := hex.EncodeToString(sum[:])
		byHash[h] = body
		entries = append(entries, manifest.Entry{Path: p, Size: int64(len(body)), SHA256: h})
	}
	m, err := manifest.New(entries)
	if err != nil {
		return err
	}
	return s.Replace(m, func(h string) (io.ReadCloser, error) {
		return io.NopCloser(strings.NewReader(byHash[h])), nil
	})
}

// A pull for one RetroArch game can't write another game's file in the
// shared saves folder, whether the game is already on disk or not.
func TestRetroArchPullStaysInItsGame(t *testing.T) {
	dir := t.TempDir()
	mkfile(t, filepath.Join(dir, "Mario.srm"), "mario")
	mkfile(t, filepath.Join(dir, "Zelda.srm"), "zelda")
	ra := &RetroArch{Dir: dir}
	mario, _ := retroarch.ParseSavePath("Mario.srm")

	saves, err := ra.Saves()
	if err != nil {
		t.Fatal(err)
	}
	var onDisk syncer.Save
	for _, s := range saves {
		if s.Game == mario.GameID {
			onDisk = s.Save
		}
	}
	fresh, _, _ := ra.SaveFor(mario.GameID, "default")
	for name, s := range map[string]syncer.Save{"Saves": onDisk, "SaveFor": fresh} {
		if err := replaceWith(s, map[string]string{"account/Zelda.srm": "evil"}); err == nil {
			t.Errorf("%s: overwrote another game's save", name)
		}
		if err := replaceWith(s, map[string]string{"account/Mario.srm": "mario-2", "account/Mario.state0": "x"}); err == nil {
			t.Errorf("%s: wrote a file that isn't a save", name)
		}
	}
	if got := read(t, filepath.Join(dir, "Zelda.srm")); got != "zelda" {
		t.Fatalf("Zelda.srm = %q", got)
	}
	if err := replaceWith(fresh, map[string]string{"account/Mario.srm": "mario-2", "account/mario.rtc": "clock"}); err != nil {
		t.Fatalf("pull of the game's own files: %v", err)
	}
	if got := read(t, filepath.Join(dir, "mario.rtc")); got != "clock" {
		t.Fatalf("mario.rtc = %q", got)
	}
}
