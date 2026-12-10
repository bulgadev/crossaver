package agent

import (
	"bytes"
	"encoding/binary"
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/bulgadev/crossaver/internal/manifest"
)

func buildTestSFO(title string) []byte {
	key := append([]byte("TITLE"), 0)
	val := append([]byte(title), 0)
	// Pad key table to 4-byte boundary.
	for len(key)%4 != 0 {
		key = append(key, 0)
	}
	keyOff := uint32(20 + 16)
	dataOff := keyOff + uint32(len(key))

	var buf bytes.Buffer
	buf.Write([]byte{0x00, 'P', 'S', 'F'})
	_ = binary.Write(&buf, binary.LittleEndian, uint32(0x00000101))
	_ = binary.Write(&buf, binary.LittleEndian, keyOff)
	_ = binary.Write(&buf, binary.LittleEndian, dataOff)
	_ = binary.Write(&buf, binary.LittleEndian, uint32(1))

	// Entry 0: TITLE
	_ = binary.Write(&buf, binary.LittleEndian, uint16(0))        // key offset
	_ = binary.Write(&buf, binary.LittleEndian, uint16(0x0204))   // UTF-8 string
	_ = binary.Write(&buf, binary.LittleEndian, uint32(len(val))) // data len
	_ = binary.Write(&buf, binary.LittleEndian, uint32(len(val))) // max len
	_ = binary.Write(&buf, binary.LittleEndian, uint32(0))        // data offset

	buf.Write(key)
	buf.Write(val)
	return buf.Bytes()
}

func makeGCI(gameID string, payload []byte) []byte {
	var hdr [64]byte
	copy(hdr[:6], gameID)
	return append(hdr[:], payload...)
}

func TestPPSSPPLayout(t *testing.T) {
	root := t.TempDir()
	slot0 := filepath.Join(root, "PSP", "SAVEDATA", "ULUS10041DATA00")
	slot1 := filepath.Join(root, "PSP", "SAVEDATA", "ULUS10041DATA01")
	other := filepath.Join(root, "PSP", "SAVEDATA", "ULES001250000")
	for _, d := range []string{slot0, slot1, other} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	mustWrite(t, filepath.Join(slot0, "PARAM.SFO"), buildTestSFO("Monster Hunter Freedom"))
	mustWrite(t, filepath.Join(slot0, "DATA.BIN"), []byte("slot0-data"))
	mustWrite(t, filepath.Join(slot1, "DATA.BIN"), []byte("slot1-data"))
	mustWrite(t, filepath.Join(other, "SAVE.BIN"), []byte("other-game"))

	em := &PPSSPP{Dir: root}
	saves, err := em.Saves()
	if err != nil {
		t.Fatal(err)
	}
	if len(saves) != 2 {
		t.Fatalf("got %d saves, want 2: %+v", len(saves), saves)
	}

	// Sorted: psp:ULES00125, psp:ULUS10041
	if saves[0].Game != "psp:ULES00125" {
		t.Fatalf("saves[0].Game = %q", saves[0].Game)
	}
	if saves[1].Game != "psp:ULUS10041" || saves[1].Title != "Monster Hunter Freedom" {
		t.Fatalf("saves[1] = %+v", saves[1])
	}
	m, err := saves[1].Save.Manifest()
	if err != nil {
		t.Fatal(err)
	}
	if len(m.Entries()) != 3 {
		t.Fatalf("ULUS10041 manifest entries = %d, want 3: %+v", len(m.Entries()), m.Entries())
	}

	// SaveFor works for a brand new PSP game on another device.
	dst := t.TempDir()
	em2 := &PPSSPP{Dir: dst}
	s, ok, err := em2.SaveFor("psp:ULUS10041", "default")
	if err != nil || !ok {
		t.Fatalf("SaveFor: ok=%v err=%v", ok, err)
	}
	if err := s.Replace(m, func(hash string) (io.ReadCloser, error) {
		for _, e := range m.Entries() {
			if e.SHA256 == hash {
				return saves[1].Save.Open(e.Path)
			}
		}
		return nil, os.ErrNotExist
	}); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(filepath.Join(dst, "PSP", "SAVEDATA", "ULUS10041DATA01", "DATA.BIN"))
	if err != nil || string(got) != "slot1-data" {
		t.Fatalf("pulled file = %q, err = %v", got, err)
	}
}

func TestDolphinLayout(t *testing.T) {
	root := t.TempDir()
	// GameCube GCI folder saves (two files for GALE01, one for GMSE01)
	gcCard := filepath.Join(root, "GC", "USA", "Card A")
	if err := os.MkdirAll(gcCard, 0o755); err != nil {
		t.Fatal(err)
	}
	mustWrite(t, filepath.Join(gcCard, "01-GALE-SuperSmashBros0110290334.gci"), makeGCI("GALE01", []byte("melee-1")))
	mustWrite(t, filepath.Join(gcCard, "01-GALE-Replay.gci"), makeGCI("GALE01", []byte("melee-2")))
	mustWrite(t, filepath.Join(gcCard, "01-GMSE-Sunshine.gci"), makeGCI("GMSE01", []byte("sunshine")))

	// Wii NAND save
	wiiData := filepath.Join(root, "Wii", "title", "00010000", "524d4745", "data")
	if err := os.MkdirAll(wiiData, 0o755); err != nil {
		t.Fatal(err)
	}
	mustWrite(t, filepath.Join(wiiData, "GameData.bin"), []byte("galaxy-save"))

	em := &Dolphin{Dir: root}
	saves, err := em.Saves()
	if err != nil {
		t.Fatal(err)
	}
	if len(saves) != 3 {
		t.Fatalf("got %d saves, want 3: %+v", len(saves), saves)
	}
	byGame := map[string]LocalSave{}
	for _, s := range saves {
		byGame[s.Game] = s
	}
	if m, err := byGame["gc:GALE01"].Save.Manifest(); err != nil || len(m.Entries()) != 2 {
		t.Fatalf("gc:GALE01 manifest = %d, err = %v", len(m.Entries()), err)
	}
	if m, err := byGame["wii:00010000-524D4745"].Save.Manifest(); err != nil || len(m.Entries()) != 1 {
		t.Fatalf("wii manifest = %d, err = %v", len(m.Entries()), err)
	}

	// Verify SaveFor for both gc: and wii:
	for _, game := range []string{"gc:GALE01", "wii:00010000-524D4745"} {
		if !handlesGame(em, game) {
			t.Errorf("handlesGame(dolphin, %q) = false", game)
		}
		if _, ok, err := em.SaveFor(game, "default"); err != nil || !ok {
			t.Errorf("SaveFor(%q): ok=%v err=%v", game, ok, err)
		}
	}
	if handlesGame(em, "switch:0100F2C0115B6000") {
		t.Error("dolphin should not handle switch games")
	}
}

func TestAzaharLayout(t *testing.T) {
	root := t.TempDir()
	saveDir := filepath.Join(root, "sdmc", "Nintendo 3DS",
		"00000000000000000000000000000000", "00000000000000000000000000000000",
		"title", "00040000", "00055d00", "data", "00000001")
	if err := os.MkdirAll(saveDir, 0o755); err != nil {
		t.Fatal(err)
	}
	mustWrite(t, filepath.Join(saveDir, "main"), []byte("pokemon-save"))

	em := &Azahar{Flavor: "azahar", Dir: root}
	saves, err := em.Saves()
	if err != nil {
		t.Fatal(err)
	}
	if len(saves) != 1 || saves[0].Game != "3ds:00040000-00055D00" {
		t.Fatalf("saves = %+v", saves)
	}
	m, err := saves[0].Save.Manifest()
	if err != nil || len(m.Entries()) != 1 || m.Entries()[0].Path != manifest.AreaAccount+"/main" {
		t.Fatalf("manifest = %+v, err = %v", m.Entries(), err)
	}

	// Pull onto a fresh empty Azahar folder.
	dst := t.TempDir()
	em2 := &Azahar{Flavor: "azahar", Dir: dst}
	s, ok, err := em2.SaveFor("3ds:00040000-00055D00", "default")
	if err != nil || !ok {
		t.Fatalf("SaveFor: ok=%v err=%v", ok, err)
	}
	if err := s.Replace(m, func(string) (io.ReadCloser, error) {
		return saves[0].Save.Open(manifest.AreaAccount + "/main")
	}); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(filepath.Join(dst, "sdmc", "Nintendo 3DS",
		azaharZeroID, azaharZeroID, "title", "00040000", "00055d00", "data", "00000001", "main"))
	if err != nil || string(got) != "pokemon-save" {
		t.Fatalf("pulled 3ds save = %q, err = %v", got, err)
	}
}

func TestPCSX2NetherSX2Layout(t *testing.T) {
	root := t.TempDir()
	card := filepath.Join(root, "memcards", "Mcd001.ps2")
	ffx1 := filepath.Join(card, "BASLUS-20312FFX00")
	ffx2 := filepath.Join(card, "BASLUS-20312FFX01")
	mgs := filepath.Join(card, "BESLES-53336MGS3")
	for _, d := range []string{ffx1, ffx2, mgs} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	// A legacy single-file .ps2 image next to the folder card should be ignored.
	mustWrite(t, filepath.Join(root, "memcards", "Mcd002.ps2"), []byte("legacy-image"))
	mustWrite(t, filepath.Join(ffx1, "BASLUS-20312FFX00"), []byte("ffx-slot1"))
	mustWrite(t, filepath.Join(ffx2, "BASLUS-20312FFX01"), []byte("ffx-slot2"))
	mustWrite(t, filepath.Join(mgs, "BESLES-53336MGS3"), []byte("mgs3-slot"))

	em := &PCSX2{Flavor: "nethersx2", Dir: root}
	saves, err := em.Saves()
	if err != nil {
		t.Fatal(err)
	}
	if len(saves) != 2 {
		t.Fatalf("got %d saves, want 2: %+v", len(saves), saves)
	}
	if saves[0].Game != "ps2:SLES-53336" || saves[1].Game != "ps2:SLUS-20312" {
		t.Fatalf("games = %q, %q", saves[0].Game, saves[1].Game)
	}
	m, err := saves[1].Save.Manifest()
	if err != nil || len(m.Entries()) != 2 {
		t.Fatalf("ps2:SLUS-20312 manifest = %+v, err = %v", m.Entries(), err)
	}
	if _, ok, err := em.SaveFor("ps2:SLUS-20312", "default"); err != nil || !ok {
		t.Fatalf("SaveFor: ok=%v err=%v", ok, err)
	}
}

func mustWrite(t *testing.T, path string, data []byte) {
	t.Helper()
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatal(err)
	}
}
