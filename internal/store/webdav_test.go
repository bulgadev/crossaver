package store

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"testing"

	"github.com/bulgadev/crossaver/internal/manifest"
	"github.com/bulgadev/crossaver/internal/retroarch"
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
