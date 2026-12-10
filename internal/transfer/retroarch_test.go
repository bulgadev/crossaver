package transfer

import (
	"errors"
	"strings"
	"testing"

	"github.com/bulgadev/crossaver/internal/manifest"
	"github.com/bulgadev/crossaver/internal/retroarch"
)

func TestRetroArchTransfer(t *testing.T) {
	smw, _ := retroarch.ParseSavePath("Snes9x/Super Mario World (USA).srm")
	zelda, _ := retroarch.ParseSavePath("Snes9x/Zelda.srm")

	// Export format offered for RetroArch games.
	fmts := Formats(smw.GameID, nil)
	if len(fmts) != 1 || fmts[0].Key != "retroarch" {
		t.Fatalf("Formats = %+v", fmts)
	}
	layout, err := Export("retroarch", smw.GameID)
	if err != nil {
		t.Fatal(err)
	}
	got := layout("account/Snes9x/Super Mario World (USA).srm")
	if len(got) != 1 || got[0] != "Snes9x/Super Mario World (USA).srm" {
		t.Fatalf("Export path = %v", got)
	}

	// Detect from a saves/ wrapper.
	res, err := Detect(smw.GameID, manifest.Manifest{}, files("RetroArch/saves/Snes9x/Super Mario World (USA).srm"))
	if err != nil {
		t.Fatal(err)
	}
	if res.Kind != "retroarch" {
		t.Errorf("Kind = %q, want retroarch", res.Kind)
	}
	entries := res.Manifest.Entries()
	if len(entries) != 1 || entries[0].Path != smw.ManifestPath {
		t.Errorf("entries = %+v", entries)
	}

	// Detect rejects another game's save in saves/.
	if _, err := Detect(smw.GameID, manifest.Manifest{}, files("saves/Snes9x/Zelda.srm")); !errors.Is(err, ErrOtherGame) {
		t.Errorf("want ErrOtherGame, got %v", err)
	}

	// Detect preserves core subfolder when uploading a loose .srm file.
	cur, _ := manifest.New([]manifest.Entry{{Path: smw.ManifestPath, Size: 4, SHA256: strings.Repeat("a", 64)}})
	res, err = Detect(smw.GameID, cur, files("Super Mario World (USA).srm"))
	if err != nil {
		t.Fatal(err)
	}
	if entries := res.Manifest.Entries(); len(entries) != 1 || entries[0].Path != smw.ManifestPath {
		t.Errorf("loose upload entries = %+v, want %s", entries, smw.ManifestPath)
	}

	// CheckName catches wrong RetroArch zip name.
	zipName := strings.ReplaceAll(zelda.GameID, ":", "-") + "-Me-1.zip"
	var other OtherGame
	if err := CheckName(zipName, smw.GameID); !errors.As(err, &other) || !other.Matches(zelda.GameID) {
		t.Errorf("CheckName(%q) = %v", zipName, err)
	}
}
