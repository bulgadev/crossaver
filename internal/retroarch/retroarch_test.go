package retroarch

import (
	"strings"
	"testing"
)

func TestParseSavePath(t *testing.T) {
	flat, ok := ParseSavePath("Super Mario World (USA).srm")
	if !ok {
		t.Fatal("expected flat .srm to parse")
	}
	if flat.RelStem != "Super Mario World (USA)" {
		t.Errorf("RelStem = %q", flat.RelStem)
	}
	if flat.Title != "Super Mario World (USA)" {
		t.Errorf("Title = %q", flat.Title)
	}
	if flat.ManifestPath != "account/Super Mario World (USA).srm" {
		t.Errorf("ManifestPath = %q", flat.ManifestPath)
	}
	if !strings.HasPrefix(flat.GameID, "retroarch:") || len(flat.GameID) != len("retroarch:")+32 {
		t.Errorf("GameID = %q", flat.GameID)
	}

	// Companion files (.srm and .rtc) share one game ID.
	srm, ok := ParseSavePath("mGBA/Pokemon - Emerald Version (USA, Europe).srm")
	if !ok {
		t.Fatal("expected core-sorted .srm to parse")
	}
	rtc, ok := ParseSavePath("mGBA/Pokemon - Emerald Version (USA, Europe).rtc")
	if !ok {
		t.Fatal("expected core-sorted .rtc to parse")
	}
	if srm.GameID != rtc.GameID {
		t.Errorf("companion files have different GameIDs: %s vs %s", srm.GameID, rtc.GameID)
	}
	if srm.Title != "Pokemon - Emerald Version (USA, Europe) · mGBA" {
		t.Errorf("Title = %q", srm.Title)
	}

	// Case-insensitive across OSes.
	upper, ok := ParseSavePath("MGBA/POKEMON - EMERALD VERSION (USA, EUROPE).SRM")
	if !ok {
		t.Fatal("expected uppercase path to parse")
	}
	if upper.GameID != srm.GameID {
		t.Errorf("case mismatch: %s vs %s", upper.GameID, srm.GameID)
	}

	// Nested core + content dir.
	nested, ok := ParseSavePath("Snes9x/snes/Chrono Trigger (v1.1).srm")
	if !ok {
		t.Fatal("expected nested path to parse")
	}
	if nested.RelStem != "Snes9x/snes/Chrono Trigger (v1.1)" {
		t.Errorf("nested RelStem = %q", nested.RelStem)
	}
	if nested.Title != "Chrono Trigger (v1.1) · Snes9x / snes" {
		t.Errorf("nested Title = %q", nested.Title)
	}
}

func TestParseSavePathIgnoresNonSaves(t *testing.T) {
	ignored := []string{
		"",
		"../secret.srm",
		"Snes9x/../secret.srm",
		".DS_Store",
		"Snes9x/.hidden.srm",
		"Thumbs.db",
		"manifest.server",
		"manifest.local",
		"Game.srm.tmp",
		"Game.srm.bak",
		"Game.srm.crossaver-new",
		"Game.state",
		"Game.state0",
		"Game.state12",
		"Game.state.auto",
		"Game.state.png",
		"Game.png",
		"retroarch.cfg",
		"Snes9x/Snes9x.opt",
	}
	for _, p := range ignored {
		if info, ok := ParseSavePath(p); ok {
			t.Errorf("ParseSavePath(%q) = %+v, want ignored", p, info)
		}
	}
}
