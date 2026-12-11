package store

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"testing"

	"github.com/bulgadev/crossaver/internal/manifest"
	"github.com/bulgadev/crossaver/internal/retroarch"
	"github.com/bulgadev/crossaver/internal/syncrule"
)

func sha(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

func TestValidateGameIDRetroArch(t *testing.T) {
	info, ok := retroarch.ParseSavePath("Snes9x/Super Mario World (USA).srm")
	if !ok {
		t.Fatal("ParseSavePath failed")
	}
	if err := ValidateGameID(info.GameID); err != nil {
		t.Fatalf("ValidateGameID(%q): %v", info.GameID, err)
	}
}

func TestWebDAVDeviceAndSaves(t *testing.T) {
	ctx := context.Background()
	s := open(t)
	acc, pl := account(t, s, "ra@example.com")
	players := []Player{pl}

	dev, prof, token, err := s.CreateWebDAVDevice(ctx, acc.ID, "Steam Deck RetroArch", 0)
	if err != nil {
		t.Fatal(err)
	}
	if dev.Kind != "retroarch" || prof.PlayerID == nil || *prof.PlayerID != players[0].ID {
		t.Fatalf("unexpected device/profile: %+v %+v", dev, prof)
	}
	gotDev, err := s.DeviceByToken(ctx, token)
	if err != nil || gotDev.ID != dev.ID {
		t.Fatalf("DeviceByToken: %+v, %v", gotDev, err)
	}

	// Put .srm then companion .rtc: both land on the same game line.
	srmInfo, _ := retroarch.ParseSavePath("mGBA/Pokemon Emerald.srm")
	rtcInfo, _ := retroarch.ParseSavePath("mGBA/Pokemon Emerald.rtc")

	snap1, changed, err := s.PutRetroArchSave(ctx, prof.ID, srmInfo.GameID, srmInfo.Title, manifest.Entry{
		Path: srmInfo.ManifestPath, Size: 5, SHA256: sha("srm-1"),
	})
	if err != nil || !changed {
		t.Fatalf("PutRetroArchSave 1: %v, changed=%v", err, changed)
	}
	// Identical upload is a no-op.
	snapSame, changed, err := s.PutRetroArchSave(ctx, prof.ID, srmInfo.GameID, srmInfo.Title, manifest.Entry{
		Path: srmInfo.ManifestPath, Size: 5, SHA256: sha("srm-1"),
	})
	if err != nil || changed || snapSame.ID != snap1.ID {
		t.Fatalf("identical PutRetroArchSave: id=%d changed=%v err=%v", snapSame.ID, changed, err)
	}
	// Companion .rtc merges with .srm.
	snap2, changed, err := s.PutRetroArchSave(ctx, prof.ID, rtcInfo.GameID, rtcInfo.Title, manifest.Entry{
		Path: rtcInfo.ManifestPath, Size: 5, SHA256: sha("rtc-1"),
	})
	if err != nil || !changed || snap2.FileCount != 2 {
		t.Fatalf("PutRetroArchSave companion: snap=%+v changed=%v err=%v", snap2, changed, err)
	}
	if snap2.ParentID == nil || *snap2.ParentID != snap1.ID {
		t.Fatalf("expected parent %d, got %v", snap1.ID, snap2.ParentID)
	}

	// Delete companion .rtc keeps .srm.
	removed, err := s.DeleteRetroArchSaveFile(ctx, prof.ID, rtcInfo.GameID, rtcInfo.ManifestPath)
	if err != nil || !removed {
		t.Fatalf("DeleteRetroArchSaveFile companion: removed=%v err=%v", removed, err)
	}
	head, err := s.RetroArchHead(ctx, players[0].ID, srmInfo.GameID)
	if err != nil || head.FileCount != 1 {
		t.Fatalf("head after companion delete: %+v, %v", head, err)
	}
	// Deleting the sole remaining save file is a no-op (never deletes saves).
	removed, err = s.DeleteRetroArchSaveFile(ctx, prof.ID, srmInfo.GameID, srmInfo.ManifestPath)
	if err != nil || removed {
		t.Fatalf("sole file delete should be no-op: removed=%v err=%v", removed, err)
	}

	// Non-save webdav files (states/configs).
	if err := s.UpsertWebDAVFile(ctx, players[0].ID, "states/mGBA/Pokemon Emerald.state", sha("st1"), "0123456789abcdef0123456789abcdef", 123); err != nil {
		t.Fatal(err)
	}
	wf, err := s.WebDAVFile(ctx, players[0].ID, "states/mGBA/Pokemon Emerald.state")
	if err != nil || wf.Size != 123 {
		t.Fatalf("WebDAVFile: %+v %v", wf, err)
	}
	ok, err := s.DeleteWebDAVFile(ctx, players[0].ID, "states/mGBA/Pokemon Emerald.state")
	if err != nil || !ok {
		t.Fatalf("DeleteWebDAVFile: ok=%v err=%v", ok, err)
	}
	if _, err := s.WebDAVFile(ctx, players[0].ID, "states/mGBA/Pokemon Emerald.state"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("want ErrNotFound after delete, got %v", err)
	}
}

func TestWebDAVFileIgnoresCase(t *testing.T) {
	ctx := context.Background()
	s := open(t)
	_, pl := account(t, s, "ra@example.com")
	for path, content := range map[string]string{"states/Game.state": "upper", "states/game.state": "lower"} {
		if err := s.UpsertWebDAVFile(ctx, pl.ID, path, sha(content), "", 1); err != nil {
			t.Fatal(err)
		}
	}
	for path, want := range map[string]string{
		"states/Game.state": "upper", // exact matches win
		"states/game.state": "lower",
	} {
		if f, err := s.WebDAVFile(ctx, pl.ID, path); err != nil || f.SHA256 != sha(want) {
			t.Errorf("WebDAVFile(%q) = %+v, %v; want %s", path, f, err, want)
		}
	}
	if f, err := s.WebDAVFile(ctx, pl.ID, "STATES/GAME.STATE"); err != nil || f.PlayerID != pl.ID {
		t.Errorf("WebDAVFile in another case = %+v, %v", f, err)
	}
}

func TestWebDAVProfileIsOnlyForRetroArch(t *testing.T) {
	ctx := context.Background()
	s := open(t)
	acc, pl := account(t, s, "ra@example.com")
	dev, _ := pair(t, s, "Switch", pl)
	if _, err := s.WebDAVProfile(ctx, dev.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("WebDAV profile for a Switch: %v", err)
	}
	profiles, _ := s.Profiles(ctx, acc.ID, dev.ID)
	for _, p := range profiles {
		if p.LocalID == WebDAVProfileLocalID {
			t.Fatal("a Switch got a WebDAV profile")
		}
	}
}

// RetroArch uploads a file without saying which version it edited, so the
// version it last uploaded or read stands in, and an upload built on an
// older version than the head is a conflict.
func TestRetroArchUploadsFollowTheSyncRule(t *testing.T) {
	ctx := context.Background()
	s := open(t)
	acc, pl := account(t, s, "ra@example.com")
	_, phone, _, err := s.CreateWebDAVDevice(ctx, acc.ID, "Phone", pl.ID)
	if err != nil {
		t.Fatal(err)
	}
	info, _ := retroarch.ParseSavePath("mGBA/Pokemon Emerald.srm")
	rtc, _ := retroarch.ParseSavePath("mGBA/Pokemon Emerald.rtc")
	put := func(content string) (Snapshot, bool) {
		t.Helper()
		snap, changed, err := s.PutRetroArchSave(ctx, phone.ID, info.GameID, info.Title,
			manifest.Entry{Path: info.ManifestPath, Size: int64(len(content)), SHA256: sha(content)})
		if err != nil {
			t.Fatal(err)
		}
		return snap, changed
	}
	open := func() int {
		t.Helper()
		lines, _ := s.Lines(ctx, acc.ID)
		c, err := s.OpenConflicts(ctx, acc.ID, lines[0].ID)
		if err != nil {
			t.Fatal(err)
		}
		return len(c)
	}

	put("v1")
	if _, _, err := s.PutRetroArchSave(ctx, phone.ID, rtc.GameID, rtc.Title,
		manifest.Entry{Path: rtc.ManifestPath, Size: 3, SHA256: sha("rtc")}); err != nil {
		t.Fatal(err)
	}
	// Another device pulls the line and moves it on.
	_, other := pair(t, s, "PC", pl)
	lines, _ := s.Lines(ctx, acc.ID)
	head := *lines[0].Head
	headFull, _ := s.Snapshot(ctx, acc.ID, head.ID)
	if err := s.Ack(ctx, other.ID, lines[0].ID, head.ID, head.ContentHash); err != nil {
		t.Fatal(err)
	}
	pcV2, _ := withFile(headFull.Manifest, manifest.Entry{Path: info.ManifestPath, Size: 5, SHA256: sha("pc-v2")})
	if res, err := s.Commit(ctx, SyncRequest{ProfileID: other.ID, GameID: info.GameID, Local: pcV2}); err != nil || res.Action != syncrule.Push {
		t.Fatalf("PC push: %+v, %v", res, err)
	}

	// Sending back the unchanged file stores nothing.
	if _, changed := put("v1"); changed || open() != 0 {
		t.Fatalf("unchanged re-upload: changed=%v, %d conflicts", changed, open())
	}
	// The file the head already has settles the phone on the head.
	if snap, changed := put("pc-v2"); changed || snap.ContentHash != pcV2.Hash() {
		t.Fatalf("upload of the head's file: changed=%v, %+v", changed, snap)
	}
	// Built on the head now, so it fast-forwards, keeping the .rtc.
	v3, changed := put("v3")
	if !changed || open() != 0 || v3.FileCount != 2 {
		t.Fatalf("fast-forward: changed=%v, %d conflicts, %+v", changed, open(), v3)
	}
	lines, _ = s.Lines(ctx, acc.ID)
	if lines[0].Head.ID != v3.ID {
		t.Fatalf("head = %d, want %d", lines[0].Head.ID, v3.ID)
	}

	// The PC pushes again; the phone, still on v3, edits offline.
	if err := s.Ack(ctx, other.ID, lines[0].ID, v3.ID, v3.ContentHash); err != nil {
		t.Fatal(err)
	}
	pcV4, _ := withFile(v3.Manifest, manifest.Entry{Path: info.ManifestPath, Size: 5, SHA256: sha("pc-v4")})
	if res, _ := s.Commit(ctx, SyncRequest{ProfileID: other.ID, GameID: info.GameID, Local: pcV4}); res.Action != syncrule.Push {
		t.Fatalf("PC push: %+v", res)
	}
	branch, changed := put("phone-v4")
	if !changed || open() != 1 || branch.ParentID == nil || *branch.ParentID != v3.ID {
		t.Fatalf("offline edit: changed=%v, %d conflicts, %+v", changed, open(), branch)
	}
	lines, _ = s.Lines(ctx, acc.ID)
	if lines[0].Head.ContentHash != pcV4.Hash() {
		t.Fatal("the phone's offline edit replaced the PC's save")
	}
	// Reading the head settles the conflict, and the next upload pushes.
	if err := s.AckRetroArchRead(ctx, phone.ID, info.GameID, lines[0].Head.ID); err != nil {
		t.Fatal(err)
	}
	if open() != 0 {
		t.Fatal("reading the head left the conflict open")
	}
	if _, changed := put("v5"); !changed {
		t.Fatal("upload after reading the head stored nothing")
	}
	lines, _ = s.Lines(ctx, acc.ID)
	if head, _ := s.Snapshot(ctx, acc.ID, lines[0].Head.ID); head.FileCount != 2 || open() != 0 {
		t.Fatalf("head after the read and upload: %+v, %d conflicts", head, open())
	}
}

func TestValidateGameIDN64(t *testing.T) {
	if err := ValidateGameID("n64:20B854B239203BAF6C961B850A4A51A2"); err != nil {
		t.Fatal(err)
	}
	if err := ValidateGameID("n64:20b854b239203baf6c961b850a4a51a2"); err == nil {
		t.Fatal("lowercase n64 id accepted")
	}
	if err := ValidateGameID("ps2:CARD-MCD001"); err != nil {
		t.Fatal(err)
	}
}
